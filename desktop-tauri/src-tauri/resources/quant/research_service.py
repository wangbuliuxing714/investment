"""Durable research queue. systemd owns jobs; HTTP and desktop disconnects do not."""
try:
    import fcntl
except ImportError:
    import winlocks as fcntl
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time
import uuid
import research
import benchmark_queue as benchmark

ROOT = research.BASE
JOBS = ROOT / 'jobs'
_TERMINAL_STATUSES = ('complete', 'error', 'skipped', 'cancelled')
_GROUP_ACTIONS = ('batch', 'benchmark')
_TERMINAL_JOB_CACHE = {}


def worker_limit():
    workers = int(os.environ.get('DESK_QUANT_WORKERS', '2'))
    return adaptive_limit(0) if workers == 0 else max(1, min(256, workers))


def memory_status():
    import psutil
    memory = psutil.virtual_memory()
    return {'availableMB': int(memory.available / 2**20), 'totalMB': int(memory.total / 2**20), 'percent': memory.percent}


def adaptive_limit(running):
    memory = memory_status()
    reserve = max(768, int(memory['totalMB'] * .08))
    extra = max(0, (memory['availableMB'] - reserve) // 768)
    ceiling = max(1, min(8, (os.cpu_count() or 2) // 2))
    # Keep a single task making progress, but never start one with critically low memory.
    if not running and memory['availableMB'] >= 384:
        extra = max(1, extra)
    return min(ceiling, running + extra)


def batch_worker_limit(parent, running=0):
    if parent.get('pkMode'):
        return min(len(parent['entries']), max(2, min(3, (os.cpu_count() or 4) // 4)))
    if parent.get('adaptive'):
        return min(len(parent['entries']), adaptive_limit(running))
    return max(1, len(parent['entries'])) if parent.get('parallelAll') else worker_limit()


def process_memory_mb(process):
    import psutil
    try:
        if process.pid <= 0:
            return 0
        owner = psutil.Process(process.pid)
        # Windows virtual environments can run the interpreter behind a small launcher.
        rss = owner.memory_info().rss
        if os.name == 'nt' and rss < 40 * 2**20:
            rss += sum(child.memory_info().rss for child in owner.children())
        return rss // 2**20
    except (psutil.NoSuchProcess, psutil.AccessDenied):
        return 0


def benchmark_plan(parent, ordered, processes, idle):
    now = time.time()
    pending = (row for row in ordered if row.get('parentId') == parent['id'] and
               row['status'] == 'queued' and row.get('retryAfter', 0) <= now)
    blocked = [row for row in ordered if row.get('parentId') == parent['id'] and row.get('providerUntil', 0) > now]
    if blocked:
        startup = max(row.get('stockStartupBars', 0) for row in blocked)
        cache = benchmark.stock_cache_index(research.DATA, parent['config']['timeframe'], int(now // 15))
        pending = filter(lambda row: benchmark.can_run_during_stock_cooldown(row, startup, cache), pending)
    active = [(row, process_memory_mb(process)) for process, row in processes.values()
              if row.get('parentId') == parent['id']]
    idle_rss = sum(min(384, process_memory_mb(process)) for process, _, owner, _ in idle if owner == parent['id'])
    cpus = getattr(os, 'process_cpu_count', os.cpu_count)() or 1
    return benchmark.admit(parent, pending, active, idle_rss, memory_status(), cpus)


def stop_orphan(row):
    if not row.get('pid'):
        return
    import psutil
    try:
        process = psutil.Process(row['pid'])
        args = process.cmdline()
        expected_ids = {row['id']}
        if row.get('slotInitId'):
            expected_ids.add(row['slotInitId'])
        if not (expected_ids & set(args)) or str(Path(__file__).resolve()) not in args:
            return
        children = process.children(recursive=True)
        for child in reversed(children):
            try:
                child.kill()
            except psutil.NoSuchProcess:
                pass
        process.kill()
        psutil.wait_procs([process, *children], timeout=5)
    except (psutil.NoSuchProcess, psutil.AccessDenied):
        pass


def _cleanup_slot_files(slot_id, directory):
    if not slot_id:
        return
    for suffix in ('.slot_done', '.slot_next'):
        (directory / (slot_id + suffix)).unlink(missing_ok=True)


def stop_running(process, row):
    _cleanup_slot_files(row.get('slotInitId'), jobdir(row))
    stop_orphan(row)
    if process.poll() is None:
        process.kill()
        try:
            process.wait(timeout=5)
        except subprocess.TimeoutExpired:
            pass


def atomic(path, value):
    _TERMINAL_JOB_CACHE.pop(str(path), None)
    temp = path.with_suffix('.tmp')
    with temp.open('w') as f:
        os.chmod(temp, 0o660)
        json.dump(value, f, allow_nan=False, default=str)
        f.flush()
        os.fsync(f.fileno())
    research.replace_file(temp, path)


def _atomic_text(path, text):
    temp = path.with_suffix(path.suffix + '.tmp')
    with temp.open('w', encoding='utf-8') as f:
        f.write(text)
    research.replace_file(temp, path)


def read(path, default=None):
    return json.loads(path.read_text()) if path.exists() else default


def jobpath(identifier, directory=None):
    if not re.fullmatch(r'[a-f0-9-]{36}', identifier):
        raise ValueError('任务编号无效')
    return (directory or JOBS) / (identifier + '.json')


def jobdir(row):
    if row.get('benchmarkCase'):
        return JOBS / 'benchmark-runs' / row['parentId']
    return JOBS


def result_path(row):
    attempt = row.get('attempt', 1)
    suffix = f'.{attempt}.result.json' if attempt > 1 else '.result.json'
    return jobdir(row) / (row['id'] + suffix)


def retry_case(row, reason, delay=0):
    attempt = row.get('attempt', 1)
    row.setdefault('previousAttempts', []).append({'attempt': attempt, 'error': row.get('error', ''),
                                                  'finishedAt': row.get('finishedAt'), 'reason': reason})
    row.update(status='queued', attempt=attempt + 1, retryAfter=time.time() + delay, error='')
    for key in ('pid', 'slotInitId', 'startedAt', 'finishedAt', 'failureKind', 'metrics'):
        row.pop(key, None)
    (jobdir(row) / (row['id'] + '.progress')).unlink(missing_ok=True)
    atomic(jobpath(row['id'], jobdir(row)), row)


def apply_retry_intent(parent):
    intent = parent.get('pendingRetries')
    if not intent:
        return
    directory = JOBS / 'benchmark-runs' / parent['id']
    for identifier in intent['caseIds']:
        row = read(jobpath(identifier, directory))
        if benchmark.may_retry(row, intent['expectedAttempt'], parent['config']):
            retry_case(row, 'manual')
    del parent['pendingRetries']
    atomic(jobpath(parent['id']), parent)


def retry_selected(payload):
    parent = read(jobpath(payload.get('job', '')))
    if not parent or parent['action'] != 'benchmark' or parent['status'] not in ('queued', 'running', 'complete'):
        raise ValueError('只能重跑仍在运行或已完成测评中的失败项目')
    if (JOBS / (parent['id'] + '.cancel')).exists():
        raise ValueError('该测评正在取消')
    if parent['status'] == 'complete' and any(r['status'] in ('queued', 'running') for r in rows()):
        raise ValueError('已有研究任务，请待其结束后再补跑')
    apply_retry_intent(parent)
    ids = payload.get('caseIds')
    attempt = payload.get('expectedAttempt', 1)
    if not isinstance(ids, list) or not ids or any(not isinstance(item, str) for item in ids):
        raise ValueError('请选择要重试的测评项目')
    if type(attempt) is not int or attempt < 1:
        raise ValueError('重试版本无效')
    requested = set(ids)
    if requested - {entry['id'] for entry in parent['entries']}:
        raise ValueError('存在不属于本次测评的项目')
    directory = JOBS / 'benchmark-runs' / parent['id']
    requeued = []
    for identifier in dict.fromkeys(ids):
        row = read(jobpath(identifier, directory))
        if benchmark.may_retry(row, attempt, parent['config']):
            requeued.append(identifier)
    if requeued:
        parent['pendingRetries'] = {'caseIds': requeued, 'expectedAttempt': attempt}
        if parent['status'] == 'complete':
            parent['status'] = 'queued'
            parent.pop('finishedAt', None)
        atomic(jobpath(parent['id']), parent)
        apply_retry_intent(parent)
    return {'requeued': requeued, 'count': len(requeued)}


def transient_failure(error):
    from urllib.error import HTTPError, URLError
    for cause in (error, error.__cause__, error.__context__):
        if isinstance(cause, HTTPError):
            return cause.code in (408, 425, 429, 500, 502, 503, 504)
        if isinstance(cause, (URLError, TimeoutError, ConnectionError)):
            return True
    # Some download helpers report a subprocess error as plain text.
    return bool(re.search(r'(?i)(?:HTTP Error |HTTP/[\d.]+ |status code[=: ]+)(?:408|425|429|500|502|503|504)\b|'
                          r'connection (?:reset|aborted)|read timed out|temporary failure in name resolution',
                          str(error)))


def worker_dir():
    suite = os.environ.get('DESK_QUANT_BENCHMARK_PARENT')
    return JOBS / 'benchmark-runs' / suite if suite else JOBS


def rows(directory=None):
    directory = directory or JOBS
    now_ns = time.time_ns()
    items = []
    seen_keys = set()
    for p in directory.glob('*.json'):
        if p.name.endswith('.result.json'):
            continue
        key = str(p)
        seen_keys.add(key)
        try:
            st = p.stat()
        except OSError:
            continue
        cached = _TERMINAL_JOB_CACHE.get(key)
        if cached is not None and cached[0] == st.st_mtime_ns and cached[1] == st.st_size:
            items.append(cached[2])
            continue
        try:
            data = json.loads(p.read_text())
        except OSError:
            continue
        if data.get('status') in _TERMINAL_STATUSES and now_ns - st.st_mtime_ns > 5_000_000_000:
            _TERMINAL_JOB_CACHE[key] = (st.st_mtime_ns, st.st_size, data)
        items.append(data)
    if directory == JOBS:
        for parent in list(items):
            if parent['action'] == 'benchmark' and parent['status'] in ('queued', 'running'):
                children = rows(JOBS / 'benchmark-runs' / parent['id'])
                items.extend(children)
                seen_keys.update(str(jobpath(ch['id'], jobdir(ch))) for ch in children)
    if directory == JOBS and len(_TERMINAL_JOB_CACHE) > len(seen_keys) + 32:
        for stale in set(_TERMINAL_JOB_CACHE) - seen_keys:
            _TERMINAL_JOB_CACHE.pop(stale, None)
    return sorted(items, key=lambda r: r['createdAt'], reverse=True)


def health():
    heartbeat = ROOT / 'heartbeat'
    return heartbeat.exists() and time.time() - heartbeat.stat().st_mtime < 30


def batch_report(parent, jobs=None):
    indexed = {r['id']: r for r in (jobs if jobs is not None else rows())}
    items = []
    for entry in parent['entries']:
        row = indexed.get(entry['id'], entry)
        item = {k: row[k] for k in ('id', 'strategyId', 'strategyName', 'displayName', 'status', 'error', 'summary', 'sha256', 'startedAt', 'finishedAt') if k in row}
        if row['status'] == 'running':
            item['progress'] = read(JOBS / (row['id'] + '.progress'))
        items.append(item)
    counts = {status: sum(r['status'] == status for r in items) for status in ('complete', 'error', 'skipped', 'cancelled', 'queued', 'running')}
    return {'items': items, 'counts': counts, 'total': len(items), 'concurrency': parent.get('concurrency', 1), 'parallelAll': parent.get('parallelAll', False),
            'pkMode': bool(parent.get('pkMode', False)),
            'adaptive': parent.get('adaptive', False), 'memory': memory_status() if parent.get('adaptive') else None,
            'finished': sum(counts[s] for s in ('complete', 'error', 'skipped', 'cancelled'))}


def reconcile_batches(jobs):
    """A parent manifest makes partial submission and service recovery durable."""
    indexed = {r['id']: r for r in jobs}
    for parent in jobs:
        if parent['action'] not in _GROUP_ACTIONS or parent['status'] not in ('queued', 'running'):
            continue
        cancelled = (JOBS / (parent['id'] + '.cancel')).exists()
        children = []
        is_benchmark = parent['action'] == 'benchmark'
        if parent.get('pendingRetries'):
            pending = parent['pendingRetries']['caseIds']
            apply_retry_intent(parent)
            for identifier in pending:
                row = indexed.get(identifier)
                if row:
                    restored = read(jobpath(identifier, jobdir(row)))
                    row.clear()
                    row.update(restored)
        windows = {w['id']: w for w in parent.get('windows', [])}
        for index, entry in enumerate(parent['entries']):
            row = indexed.get(entry['id'])
            if row is None:
                if is_benchmark:
                    # An untouched scenario already exists durably in the parent manifest.
                    row = benchmark.child(parent, entry, windows[entry['windowId']], index)
                else:
                    row = dict(entry)
                    atomic(jobpath(row['id']), row)
                jobs.append(row)
                indexed[row['id']] = row
            if cancelled and row['status'] == 'queued':
                row.update(status='cancelled', error='已取消批量回测')
                if not is_benchmark:
                    atomic(jobpath(row['id']), row)
            children.append(row)
        if all(r['status'] not in ('queued', 'running') for r in children):
            result = benchmark.report(parent, indexed, cancelled) if is_benchmark else batch_report(parent, jobs)
            atomic(JOBS / (parent['id'] + '.result.json'), result)
            if is_benchmark:
                parent['benchmarkOverview'] = benchmark.overview(result)
            parent.update(status='cancelled' if cancelled else 'complete', finishedAt=time.time())
            atomic(jobpath(parent['id']), parent)


def finish(row, output):
    skipped = output.get('unsupported') or output.get('failureKind') == 'pre_listing'
    status = 'skipped' if skipped else 'error' if 'error' in output else 'complete'
    if output.get('cancelled') or (jobdir(row) / (row['id'] + '.cancel')).exists():
        status = 'cancelled'
    row.update(status=status, error=output.get('error', ''), finishedAt=time.time())
    if row.get('benchmarkCase') and 'summary' in output:
        row.update(benchmark.result_fields(output))
    elif 'summary' in output:
        row['summary'] = {k: v for k, v in output['summary'].items() if k not in ('curve', 'trades', 'native', 'assumptions', 'pairBreakdown')}
    if row.get('benchmarkCase') and output.get('failureKind'):
        row['failureKind'] = output['failureKind']
        attempt = row.get('attempt', 1)
        if status == 'error' and not (JOBS / (row['parentId'] + '.cancel')).exists():
            if row['failureKind'] == 'provider_rate_limit' and output.get('retryAfterSeconds'):
                delay = max(1, output['retryAfterSeconds'])
                row.update(providerUntil=time.time() + delay, stockStartupBars=output.get('stockStartupBars', 0))
                reason = 'shared_cooldown' if output.get('sharedCooldown') else 'provider_rate_limit'
                prior = row.get('previousAttempts', [])
                if sum(a['reason'] == reason for a in prior) < 2:
                    retry_case(row, reason, delay)
                    return
            elif row['failureKind'] == 'transient' and attempt < 3:
                retry_case(row, 'transient', 30 * attempt)
                return
    atomic(jobpath(row['id'], jobdir(row)), row)


def with_progress(row, jobs=None, overview=False):
    if row is None:
        return None
    result = {k: v for k, v in row.items() if k not in
              ('entries', 'frozenStrategy', 'strategyDirectory', 'windows', 'assetFees', 'benchmarkOverview', 'pendingRetries')}
    result['progress'] = read(jobdir(row) / (row['id'] + '.progress'))
    if row['action'] == 'benchmark':
        if row['status'] in _TERMINAL_STATUSES:
            if overview and row['benchmarkOverview'].get('failureSchema') in (1, benchmark.FAILURE_SCHEMA):
                report = row['benchmarkOverview']
            else:
                report = benchmark.normalize_saved_report(read(JOBS / (row['id'] + '.result.json')), row['config'])
                if overview:
                    report = benchmark.overview(report)
        else:
            indexed = {item['id']: item for item in (jobs if jobs is not None else rows())}
            report = benchmark.report(row, indexed, (JOBS / (row['id'] + '.cancel')).exists())
        result['benchmark'] = report
        result['progress'] = {'stage': 'benchmark',
                              'message': f"策略测评已完成 {report['finished']}/{report['total']} 项"}
    if row['action'] == 'batch':
        result['batch'] = batch_report(row, jobs)
        running = [r for r in result['batch']['items'] if r['status'] == 'running']
        if running:
            messages = [r['strategyName'] + ' · ' + (r.get('progress') or {}).get('message', '正在准备回测') for r in running[:3]]
            result['progress'] = {'stage': 'batch', 'message': f"已完成 {result['batch']['finished']}/{result['batch']['total']} · 并发 {len(running)}/{result['batch']['concurrency']} · " + '；'.join(messages)}
        elif row.get('adaptive') and row['status'] in ('queued', 'running'):
            result['progress'] = {'stage': 'waiting-memory', 'message': '正在等待可用内存，内存恢复后自动继续。'}
    return result


def dispatch(action, payload):
    ROOT.mkdir(parents=True, exist_ok=True)
    JOBS.mkdir(exist_ok=True)
    with (ROOT / 'queue.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        if action == 'status':
            from features import indicator_overview
            result = research.dispatch('status', {})
            jobs = rows()
            top = [r for r in jobs if not r.get('parentId')]
            active = next((r for r in top if r['status'] in ('queued', 'running')), None)
            result.update({'serviceReady': health(), 'workerLimit': worker_limit(), 'activeJob': with_progress(active, jobs),
                           'indicatorOverview': indicator_overview(ROOT),
                           'records': [with_progress(r, jobs, overview=True) for r in [r for r in top if
                                       (r['action'] == 'run' and r['status'] == 'complete') or
                                       (r['action'] in _GROUP_ACTIONS and r['status'] in ('complete', 'cancelled'))][:30]]})
            return result
        if action == 'import-feed':
            from features import import_feed
            return import_feed(ROOT, payload)
        if action == 'retry-benchmark':
            return retry_selected(payload)
        if action in ('import', 'export'):
            return research.dispatch(action, payload)
        if action == 'submit':
            if not health():
                raise ValueError('回测服务未就绪')
            if any(r['status'] in ('queued', 'running') for r in rows()):
                raise ValueError('已有回测或数据下载任务')
            operation = payload.pop('operation', '')
            pk_ids = payload.pop('pkStrategies', None)
            if operation not in ('run', 'download', 'batch', 'benchmark'):
                raise ValueError('无效研究操作')
            if operation == 'benchmark':
                payload = benchmark.template(payload)
            payload = research.normalize_config(payload)
            research.settings(payload)
            explicit_ids = pk_ids if isinstance(pk_ids, list) else []
            if operation != 'batch':
                explicit_ids = [payload.get('strategy')]
            strategies = research.catalog(explicit_ids)
            selected = next((r for r in strategies if r['id'] == payload.get('strategy')), None)
            if not strategies or (operation != 'batch' and not selected):
                raise ValueError('请选择有效的 Freqtrade 策略')
            identifier = str(uuid.uuid4())
            row = {'id': identifier, 'action': operation, 'status': 'queued', 'createdAt': time.time(),
                   'strategyName': (selected.get('displayName') or selected['name']) if selected else '',
                   'config': payload, 'sha256': selected['sha256'] if selected else '',
                   'fingerprint': selected.get('fingerprint') if selected else None}
            if operation == 'benchmark':
                row.update(adaptive=os.environ.get('DESK_QUANT_WORKERS') == '0', concurrency=worker_limit())
                benchmark.initialize(row, selected, JOBS)
                (JOBS / 'benchmark-runs' / identifier).mkdir(parents=True, exist_ok=True)
            elif operation == 'batch':
                if pk_ids is not None:
                    if not isinstance(pk_ids, list):
                        raise ValueError('PK 策略列表无效')
                    dedup_ids = list(dict.fromkeys(sid for sid in pk_ids if isinstance(sid, str)))
                    if len(dedup_ids) < 2:
                        raise ValueError('策略 PK 请至少选择 2 个不同的策略')
                    by_id = {s['id']: s for s in strategies}
                    chosen = [by_id[sid] for sid in dedup_ids if sid in by_id]
                    if len(chosen) != len(dedup_ids):
                        raise ValueError('部分所选 PK 策略不存在，请刷新策略库后重试')
                    row['pkMode'] = True
                    row['adaptive'] = False
                    row['parallelAll'] = False
                    row['concurrency'] = min(len(chosen), max(2, min(3, (os.cpu_count() or 4) // 4)))
                    row['strategyName'] = f'策略 PK · {len(chosen)} 强对决'
                    row['config'] = {**payload, 'pkStrategies': dedup_ids}
                    target_list = chosen
                else:
                    row['adaptive'] = os.environ.get('DESK_QUANT_WORKERS') == '0'
                    row['parallelAll'] = False
                    row['concurrency'] = worker_limit()
                    row['strategyName'] = f'全部策略 · {len(strategies)} 个'
                    target_list = strategies
                row['entries'] = []
                for index, strategy in enumerate(target_list):
                    req_feats = sorted(set((payload.get('features') or []) + list(strategy.get('requiredFeatures') or [])))
                    entry_cfg = {**payload, 'strategy': strategy['id'], 'features': req_feats}
                    row['entries'].append({'id': str(uuid.uuid4()), 'parentId': identifier, 'action': 'run',
                        'status': 'queued', 'createdAt': row['createdAt'] + index * .000001,
                        'strategyId': strategy['id'],
                        'strategyName': strategy['name'],
                        'displayName': strategy.get('displayName') or strategy['name'],
                        'config': entry_cfg,
                        'sha256': strategy['sha256'], 'fingerprint': strategy.get('fingerprint'), 'error': ''})
            atomic(jobpath(identifier), row)
            if operation == 'batch':
                # Persist the complete manifest first; a killed helper can be recovered.
                for entry in row['entries']:
                    atomic(jobpath(entry['id']), entry)
            return with_progress(row)
        if action == 'job':
            path = jobpath(payload.get('job', ''))
            if not path.exists():
                path = next((JOBS / 'benchmark-runs').glob('*/' + path.name), path)
            row = read(path)
            if row is None:
                raise ValueError('任务不存在')
            if row['status'] == 'complete' and row['action'] not in _GROUP_ACTIONS:
                row['result'] = read(result_path(row))
            return with_progress(row)
        if action == 'cancel':
            identifier = payload.get('job', '')
            row = read(jobpath(identifier))
            if row and row['status'] in ('queued', 'running'):
                (JOBS / (identifier + '.cancel')).touch()
                if row['action'] == 'batch':
                    for entry in row['entries']:
                        child = read(jobpath(entry['id']), entry)
                        if child['status'] in ('queued', 'running'):
                            (JOBS / (child['id'] + '.cancel')).touch()
                    reconcile_batches(rows())
                elif row['action'] == 'benchmark':
                    jobs = rows()
                    for child in jobs:
                        if child.get('parentId') == identifier and child['status'] == 'running':
                            (jobdir(child) / (child['id'] + '.cancel')).touch()
                    reconcile_batches(jobs)
            return {'message': '已请求取消回测任务'}
        raise ValueError('不支持的研究操作')


def serve(ticks=None):
    ROOT.mkdir(parents=True, exist_ok=True)
    JOBS.mkdir(exist_ok=True)
    with (ROOT / 'worker.lock').open('a') as instance:
        fcntl.flock(instance, fcntl.LOCK_EX | fcntl.LOCK_NB)
        # systemd kills the entire old worker group before restarting this service.
        with (ROOT / 'queue.lock').open('a') as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            for stale_slot in list(JOBS.glob('*.slot_done')) + list(JOBS.glob('*.slot_next')):
                stale_slot.unlink(missing_ok=True)
            for row in rows():
                if row['action'] in _GROUP_ACTIONS and row['status'] in ('queued', 'running'):
                    row['concurrency'] = batch_worker_limit(row)
                    atomic(jobpath(row['id']), row)
                if row['status'] == 'running':
                    if row['action'] in _GROUP_ACTIONS:
                        continue
                    stop_orphan(row)
                    output = read(result_path(row))
                    if output is not None:
                        finish(row, output)
                        continue
                    row.update(status='queued' if row.get('parentId') else 'error',
                               error='回测服务曾重启，' + ('正在恢复批量回测' if row.get('parentId') else '请重新运行；此前结果保留'))
                    atomic(jobpath(row['id'], jobdir(row)), row)
        processes = {}
        count = 0
        while ticks is None or count < ticks:
            count += 1
            (ROOT / 'heartbeat').touch()
            with (ROOT / 'queue.lock').open('a') as lock:
                fcntl.flock(lock, fcntl.LOCK_EX)
                idle_warm_slots = []
                for identifier, (process, current) in list(processes.items()):
                    directory = jobdir(current)
                    state = read(directory / (identifier + '.progress'), {})
                    elapsed = time.time() - current['startedAt']
                    cancelled = (directory / (identifier + '.cancel')).exists()
                    stalled = elapsed > 180 and state.get('stage', 'checking') == 'checking'
                    if process.poll() is None and (cancelled or stalled or elapsed > 1200):
                        stop_running(process, current)
                        output = {'cancelled': True} if cancelled else {'error': '加载引擎超过 3 分钟，已停止；请检查可用内存。' if stalled else '回测超过 20 分钟，已停止。'}
                        atomic(result_path(current), output)
                        finish(current, output)
                        del processes[identifier]
                        continue
                    slot_id = current.get('slotInitId')
                    done_file = directory / (slot_id + '.slot_done') if slot_id else None
                    if done_file is not None and process.poll() is None and done_file.exists():
                        try:
                            done_job = done_file.read_text(encoding='utf-8').strip()
                        except OSError:
                            done_job = ''
                        if done_job == identifier:
                            done_file.unlink(missing_ok=True)
                            output = read(result_path(current), {'error': '回测工作进程异常结束'})
                            finish(current, output)
                            del processes[identifier]
                            idle_warm_slots.append((process, slot_id, current.get('parentId'), directory))
                            continue
                    if process.poll() is not None:
                        _cleanup_slot_files(slot_id, directory)
                        output = read(result_path(current), {'error': '回测工作进程异常结束'})
                        finish(current, output)
                        del processes[identifier]
                jobs = rows()
                reconcile_batches(jobs)
                parents = {r['id']: r for r in jobs if r['action'] in _GROUP_ACTIONS}
                ordered = sorted(jobs, key=lambda r: r['createdAt'])
                admitted = set()
                for parent in parents.values():
                    if parent['status'] not in ('queued', 'running'):
                        continue
                    if parent['action'] == 'benchmark':
                        limit, admitted = benchmark_plan(parent, ordered, processes, idle_warm_slots)
                    elif parent.get('adaptive'):
                        limit = batch_worker_limit(parent, len(processes) + len(idle_warm_slots))
                    else:
                        continue
                    if parent.get('concurrency') != limit:
                        parent['concurrency'] = limit
                        atomic(jobpath(parent['id']), parent)
                for current in ordered:
                    if current['status'] != 'queued' or current['action'] in _GROUP_ACTIONS:
                        continue
                    parent = parents.get(current.get('parentId'))
                    if current.get('benchmarkCase'):
                        if current['id'] not in admitted:
                            continue
                    elif len(processes) >= (batch_worker_limit(parent, len(processes) + len(idle_warm_slots)) if parent else 1):
                        break
                    directory = jobdir(current)
                    if (directory / (current['id'] + '.cancel')).exists():
                        current.update(status='cancelled', error='已取消回测任务')
                        atomic(jobpath(current['id'], directory), current)
                        continue
                    matching_idx = next((idx for idx, (_, _, pid, _) in enumerate(idle_warm_slots)
                                         if parent and pid == parent['id']), None)
                    if matching_idx is not None:
                        warm_proc, slot_id, _, _ = idle_warm_slots.pop(matching_idx)
                        if warm_proc.poll() is None:
                            current.update(status='running', startedAt=time.time(), pid=warm_proc.pid, slotInitId=slot_id)
                            if parent and parent['status'] != 'running':
                                parent['status'] = 'running'
                                atomic(jobpath(parent['id']), parent)
                            atomic(jobpath(current['id'], directory), current)
                            _atomic_text(directory / (slot_id + '.slot_next'), current['id'])
                            processes[current['id']] = (warm_proc, current)
                            (ROOT / 'heartbeat').touch()
                            continue
                        _cleanup_slot_files(slot_id, directory)
                    serial_start = parent and parent.get('adaptive') and not current.get('benchmarkCase')
                    if serial_start and any(
                        time.time() - item['startedAt'] < 1.5 or read(jobdir(item) / (item['id'] + '.progress'), {}).get('stage', 'checking') == 'checking'
                        for _, item in processes.values()):
                        break
                    current.update(status='running', startedAt=time.time())
                    if parent and parent['status'] != 'running':
                        parent['status'] = 'running'
                        atomic(jobpath(parent['id']), parent)
                    slot_id = current['id'] if parent else None
                    if slot_id:
                        _cleanup_slot_files(slot_id, directory)
                        current['slotInitId'] = slot_id
                    atomic(jobpath(current['id'], directory), current)
                    environment = {**os.environ, 'OPENBLAS_NUM_THREADS': '1', 'OMP_NUM_THREADS': '1',
                                   'MKL_NUM_THREADS': '1', 'NUMEXPR_NUM_THREADS': '1'}
                    if slot_id:
                        environment['DESK_QUANT_SLOT'] = slot_id
                    if current.get('benchmarkCase'):
                        environment['DESK_QUANT_BENCHMARK_PARENT'] = parent['id']
                    try:
                        with (directory / (current['id'] + '.log')).open('w') as log:
                            options = {'creationflags': subprocess.CREATE_NO_WINDOW} if os.name == 'nt' else {}
                            process = subprocess.Popen([sys.executable, __file__, 'worker', current['id']], stdout=log, stderr=log, env=environment, **options)
                        current['pid'] = process.pid
                        atomic(jobpath(current['id'], directory), current)
                        processes[current['id']] = (process, current)
                        (ROOT / 'heartbeat').touch()
                        if serial_start:
                            break
                    except OSError as error:
                        _cleanup_slot_files(slot_id, directory)
                        finish(current, {'error': '无法启动回测进程：' + str(error)})
                for warm_proc, slot_id, _, directory in idle_warm_slots:
                    if warm_proc.poll() is None:
                        try:
                            _atomic_text(directory / (slot_id + '.slot_next'), 'STOP')
                        except OSError:
                            pass
            time.sleep(0.15)


def _run_worker_job(identifier):
    directory = worker_dir()
    row = read(jobpath(identifier, directory))
    try:
        if row.get('benchmarkCase'):
            parent = read(jobpath(row['parentId']))
            research.seed_data()
            result = research.execute('run', {**row['config'], 'job': identifier,
                                      '_strategyFingerprint': parent['fingerprint']},
                                      parent['frozenStrategy'], parent['strategyDirectory'])
        else:
            strategy = research.find_strategy(row['config']['strategy'])
            if not strategy or strategy['sha256'] != row['sha256']:
                raise ValueError('策略源码已改变，请重新提交回测')
            if row.get('fingerprint') and strategy.get('fingerprint') != row['fingerprint']:
                raise ValueError('策略源码或旁置参数已改变，请重新提交回测')
            result = research.dispatch(row['action'], {**row['config'], 'job': identifier,
                                                       '_strategyFingerprint': row.get('fingerprint') or strategy.get('fingerprint')})
    except Exception as error:
        result = {'error': str(error), 'unsupported': isinstance(error, research.UnsupportedStrategyError),
                  'cancelled': isinstance(error, research.ResearchCancelledError)}
        kind = getattr(error, 'failure_kind', None)
        if row.get('benchmarkCase') and kind in ('provider_rate_limit', 'data_coverage', 'pre_listing'):
            result['failureKind'] = kind
            if kind == 'provider_rate_limit':
                result.update(retryAfterSeconds=getattr(error, 'retry_after_seconds', 0),
                              sharedCooldown=bool(getattr(error, 'shared_cooldown', False)),
                              stockStartupBars=getattr(error, 'startup_bars', 0))
        elif row.get('benchmarkCase') and transient_failure(error):
            result['failureKind'] = 'transient'
        elif isinstance(error, research.DataCoverageError):
            result['failureKind'] = 'data_coverage'
        elif result['unsupported']:
            result['failureKind'] = 'unsupported'
    atomic(result_path(row), result)


def worker(identifier):
    slot_id = os.environ.get('DESK_QUANT_SLOT', '').strip()
    if not slot_id or not re.fullmatch(r'[a-f0-9-]{36}', slot_id):
        _run_worker_job(identifier)
        return
    current_id = identifier
    directory = worker_dir()
    next_file = directory / (slot_id + '.slot_next')
    done_file = directory / (slot_id + '.slot_done')
    while True:
        _run_worker_job(current_id)
        try:
            _atomic_text(done_file, current_id)
        except OSError:
            return
        deadline = time.monotonic() + (30.0 if os.environ.get('DESK_QUANT_BENCHMARK_PARENT') else 3.0)
        next_cmd = None
        while time.monotonic() < deadline:
            if next_file.exists():
                try:
                    next_cmd = next_file.read_text(encoding='utf-8').strip()
                    next_file.unlink(missing_ok=True)
                    break
                except OSError:
                    pass
            time.sleep(0.02)
        if not next_cmd or next_cmd == 'STOP' or not re.fullmatch(r'[a-f0-9-]{36}', next_cmd):
            done_file.unlink(missing_ok=True)
            return
        current_id = next_cmd
        try:
            log_handle = (directory / (current_id + '.log')).open('w', encoding='utf-8')
            sys.stdout.flush()
            sys.stderr.flush()
            os.dup2(log_handle.fileno(), 1)
            os.dup2(log_handle.fileno(), 2)
            log_handle.close()
        except OSError:
            pass


if __name__ == '__main__':
    os.umask(0o007)
    if sys.argv[1] == 'serve':
        try:
            serve()
        except BlockingIOError:
            pass  # An existing queue owns the lock, even during a slow heartbeat.
    elif sys.argv[1] == 'worker':
        worker(sys.argv[2])
    else:
        try:
            print(json.dumps(dispatch(sys.argv[1], json.load(sys.stdin)), allow_nan=False, default=str))
        except Exception as error:
            print(json.dumps({'error': str(error)}))
