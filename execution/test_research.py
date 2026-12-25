"""Durable queue tests in the native venv; no trading credentials or network."""
import os
import sys
sys.path.insert(0, os.environ.get('DESK_QUANT_TEST_HOME', '/opt/investment-quant'))
import research
import research_service as q
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch


class QueueTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        q.ROOT = Path(self.tmp.name)
        q.JOBS = q.ROOT/'jobs'
        q.JOBS.mkdir()
        (q.ROOT/'heartbeat').touch()
        self.config = {'strategy': 'freqtrade/community/Test.py:Example'}
        self.catalog = patch.object(research, 'catalog', return_value=[{'id': self.config['strategy'], 'name': 'Example', 'sha256': 'abc'}])
        self.catalog.start()
        self.addCleanup(self.catalog.stop)
        normalizer = patch.object(research, 'normalize_config', side_effect=lambda p: dict(p))
        normalizer.start()
        self.addCleanup(normalizer.stop)
        mock = patch.object(research, 'settings')
        mock.start()
        self.addCleanup(mock.stop)
        workers = patch.dict(os.environ, {'DESK_QUANT_WORKERS': '2'})
        workers.start()
        self.addCleanup(workers.stop)

    def submit(self):
        return q.dispatch('submit', {**self.config, 'operation': 'run'})

    def test_disconnect_does_not_cancel_and_second_job_is_rejected(self):
        row = self.submit()
        self.assertEqual(q.dispatch('job', {'job': row['id']})['status'], 'queued')
        self.assertFalse((q.JOBS/(row['id']+'.cancel')).exists())
        with self.assertRaises(ValueError): self.submit()
        q.dispatch('cancel', {'job': row['id']})
        with patch.object(q.time, 'sleep'): q.serve(ticks=1)
        self.assertEqual(q.read(q.jobpath(row['id']))['status'], 'cancelled')

    def test_interrupted_worker_is_marked_and_completed_results_survive_restart(self):
        row = self.submit()
        row['status'] = 'running'
        q.atomic(q.jobpath(row['id']), row)
        with patch.object(q.time, 'sleep'): q.serve(ticks=1)
        self.assertIn('重启', q.read(q.jobpath(row['id']))['error'])
        row['status'] = 'complete'
        q.atomic(q.jobpath(row['id']), row)
        q.atomic(q.JOBS/(row['id']+'.result.json'), {'summary': {'netReturn': 2}})
        with patch.object(q.time, 'sleep'): q.serve(ticks=1)
        self.assertEqual(q.dispatch('job', {'job': row['id']})['result']['summary']['netReturn'], 2)

    def test_worker_rejects_changed_source_and_never_runs_it(self):
        row = self.submit()
        row['sha256'] = 'different'
        q.atomic(q.jobpath(row['id']), row)
        with patch.object(research, 'dispatch') as execute:
            q.worker(row['id'])
        execute.assert_not_called()
        self.assertIn('源码已改变', q.read(q.JOBS/(row['id']+'.result.json'))['error'])

    def test_restart_recovers_written_standalone_result_before_manifest_finish(self):
        row = self.submit()
        row['status'] = 'running'
        q.atomic(q.jobpath(row['id']), row)
        q.atomic(q.JOBS/(row['id']+'.result.json'), {'summary': {'netReturn': 7}})
        with patch.object(q.subprocess, 'Popen') as launch, patch.object(q.time, 'sleep'):
            q.serve(ticks=0)
        launch.assert_not_called()
        restored = q.dispatch('job', {'job': row['id']})
        self.assertEqual(restored['status'], 'complete')
        self.assertEqual(restored['result']['summary']['netReturn'], 7)

    def test_worker_rejects_sidecar_changes_even_when_python_source_is_unchanged(self):
        strategy = {'id': self.config['strategy'], 'name': 'Example', 'sha256': 'abc', 'fingerprint': 'original-params'}
        with patch.object(research, 'catalog', return_value=[strategy]):
            row = self.submit()
        strategy = {**strategy, 'fingerprint': 'changed-params'}
        with patch.object(research, 'catalog', return_value=[strategy]), patch.object(research, 'dispatch') as execute:
            q.worker(row['id'])
        execute.assert_not_called()
        self.assertIn('参数', q.read(q.JOBS/(row['id']+'.result.json'))['error'])

    def test_job_path_cannot_escape_queue(self):
        with self.assertRaises(ValueError): q.dispatch('job', {'job': '../../config.json'})

    def test_data_preparation_progress_is_returned_without_polluting_job_history(self):
        row = self.submit()
        q.atomic(q.JOBS/(row['id']+'.progress'), {'stage': 'downloading', 'message': '正在自动补齐行情'})
        self.assertEqual(q.dispatch('job', {'job': row['id']})['progress']['stage'], 'downloading')
        self.assertEqual(len(q.rows()), 1)

    def batch_catalog(self, explicit_ids=()):
        return [{'id': f'freqtrade/community/{name}.py:{name}', 'name': name, 'sha256': 'abc', 'short': name == 'Short'} for name in ['Good', 'Bad', 'Short']]

    def test_batch_captures_all_strategies_and_isolates_failures(self):
        from types import SimpleNamespace
        with patch.object(research, 'catalog', side_effect=self.batch_catalog):
            parent = q.dispatch('submit', {**self.config, 'operation': 'batch'})
            self.assertEqual(parent['batch']['total'], 3)
            self.assertEqual(parent['batch']['counts']['skipped'], 0)
            def execute(action, payload):
                if 'Bad.py' in payload['strategy']: raise ValueError('strategy failed')
                return {'summary': {'netReturn': 2, 'curve': [1], 'trades': [1], 'native': {'big': True}}}
            def spawn(command, **kwargs):
                q.worker(command[-1])
                return SimpleNamespace(poll=lambda: 0, pid=0)
            with patch.object(research, 'dispatch', side_effect=execute), patch.object(q.subprocess, 'Popen', side_effect=spawn), patch.object(q.time, 'sleep'):
                q.serve(ticks=5)
        finished = q.dispatch('job', {'job': parent['id']})
        self.assertEqual(finished['status'], 'complete')
        self.assertEqual(finished['batch']['counts']['complete'], 2)
        self.assertEqual(finished['batch']['counts']['error'], 1)
        self.assertEqual(finished['batch']['counts']['skipped'], 0)
        good = next(r for r in finished['batch']['items'] if r['strategyName'] == 'Good')
        self.assertNotIn('curve', good['summary'])
        self.assertEqual(q.dispatch('job', {'job': good['id']})['result']['summary']['netReturn'], 2)

    def test_batch_cancel_cancels_remainder_and_keeps_completed_results(self):
        with patch.object(research, 'catalog', side_effect=self.batch_catalog):
            parent = q.dispatch('submit', {**self.config, 'operation': 'batch'})
        good = next(r for r in q.rows() if r.get('parentId') and r['strategyName'] == 'Good')
        q.finish(good, {'summary': {'netReturn': 4}})
        q.atomic(q.JOBS/(good['id']+'.result.json'), {'summary': {'netReturn': 4}})
        q.dispatch('cancel', {'job': parent['id']})
        report = q.dispatch('job', {'job': parent['id']})
        self.assertEqual(report['status'], 'cancelled')
        self.assertEqual(report['batch']['counts']['complete'], 1)
        self.assertEqual(report['batch']['counts']['cancelled'], 2)
        self.assertEqual(q.dispatch('job', {'job': good['id']})['result']['summary']['netReturn'], 4)

    def test_batch_manifest_recovers_partial_submission_and_interrupted_child(self):
        with patch.object(research, 'catalog', side_effect=self.batch_catalog):
            public = q.dispatch('submit', {**self.config, 'operation': 'batch'})
        parent = q.read(q.jobpath(public['id']))
        missing = parent['entries'][0]
        q.jobpath(missing['id']).unlink()
        q.reconcile_batches(q.rows())
        self.assertTrue(q.jobpath(missing['id']).exists())
        child = q.read(q.jobpath(missing['id']))
        child['status'] = 'running'
        q.atomic(q.jobpath(child['id']), child)
        with patch.object(q.subprocess, 'Popen') as spawn, patch.object(q.time, 'sleep'):
            q.serve(ticks=0)
        spawn.assert_not_called()
        self.assertEqual(q.read(q.jobpath(child['id']))['status'], 'queued')

    def test_running_cancel_survives_marker_cleanup_and_restart(self):
        row = self.submit()
        row['status'] = 'running'
        q.atomic(q.jobpath(row['id']), row)
        marker = q.JOBS / (row['id'] + '.cancel')
        marker.touch()
        def cancelled(*args):
            try: research.check_cancel(marker, q.time.monotonic())
            finally: marker.unlink()
        with patch.object(research, 'dispatch', side_effect=cancelled):
            q.worker(row['id'])
        self.assertFalse(marker.exists())
        output = q.read(q.JOBS / (row['id'] + '.result.json'))
        self.assertTrue(output['cancelled'])
        q.finish(row, output)
        self.assertEqual(q.dispatch('job', {'job': row['id']})['status'], 'cancelled')

    def test_short_strategies_are_queued_for_futures_instead_of_skipped(self):
        strategies = [{**s, 'short': True} for s in self.batch_catalog()]
        with patch.object(research, 'catalog', return_value=strategies):
            parent = q.dispatch('submit', {**self.config, 'operation': 'batch'})
        with patch.object(q.subprocess, 'Popen') as spawn, patch.object(q.time, 'sleep'):
            q.serve(ticks=0)
        spawn.assert_not_called()
        report = q.dispatch('job', {'job': parent['id']})
        self.assertEqual(report['status'], 'queued')
        self.assertEqual(report['batch']['counts']['skipped'], 0)
        self.assertEqual(report['batch']['counts']['queued'], 3)

    def test_parallel_slots_refill_and_cancel_all_active_workers(self):
        from types import SimpleNamespace
        strategies = self.batch_catalog() + [{'id': 'Third', 'name': 'Third', 'sha256': 'abc'}]
        with patch.object(research, 'catalog', return_value=strategies):
            parent = q.dispatch('submit', {**self.config, 'operation': 'batch'})
        launched = []
        def spawn(command, **kwargs):
            self.assertEqual(kwargs['env']['OPENBLAS_NUM_THREADS'], '1')
            process = SimpleNamespace(code=None, pid=0)
            process.poll = lambda: process.code
            launched.append((command[-1], process))
            return process
        ticks = 0
        def advance(_):
            nonlocal ticks
            ticks += 1
            report = q.dispatch('job', {'job': parent['id']})['batch']
            if ticks == 1:
                self.assertEqual(len(launched), 2, 'Both workers must start before either finishes')
                self.assertEqual(report['counts']['running'], 2)
                self.assertEqual(report['counts']['queued'], 2)
                self.assertEqual(report['concurrency'], 2)
                q.atomic(q.JOBS/(launched[0][0]+'.result.json'), {'summary': {'netReturn': 1}})
                launched[0][1].code = 0
            elif ticks == 2:
                self.assertEqual(len(launched), 3, 'A free slot must refill while another worker is running')
                self.assertEqual(report['counts']['complete'], 1)
                self.assertEqual(report['counts']['running'], 2)
                q.dispatch('cancel', {'job': parent['id']})
                for identifier, process in launched[1:]:
                    self.assertTrue((q.JOBS/(identifier+'.cancel')).exists())
                    q.atomic(q.JOBS/(identifier+'.result.json'), {'error': 'cancelled', 'cancelled': True})
                    process.code = 0
        with patch.object(q.subprocess, 'Popen', side_effect=spawn), patch.object(q.time, 'sleep', side_effect=advance):
            q.serve(ticks=4)
        report = q.dispatch('job', {'job': parent['id']})
        self.assertEqual(report['status'], 'cancelled')
        self.assertEqual(report['batch']['counts']['complete'], 1)
        self.assertEqual(report['batch']['counts']['cancelled'], 3)

    def test_restart_recovers_multiple_workers_and_keeps_written_results(self):
        with patch.object(research, 'catalog', side_effect=self.batch_catalog):
            public = q.dispatch('submit', {**self.config, 'operation': 'batch'})
        children = [r for r in q.rows() if r.get('parentId') and r['status'] == 'queued']
        for child in children:
            child['status'] = 'running'
            q.atomic(q.jobpath(child['id']), child)
        q.atomic(q.JOBS/(children[0]['id']+'.result.json'), {'summary': {'netReturn': 7}})
        with patch.object(q.time, 'sleep'): q.serve(ticks=0)
        self.assertEqual(q.read(q.jobpath(children[0]['id']))['status'], 'complete')
        self.assertEqual(q.read(q.jobpath(children[1]['id']))['status'], 'queued')
        self.assertEqual(q.dispatch('job', {'job': public['id']})['batch']['concurrency'], 2)

    def test_adaptive_batch_ramps_up_and_stops_starting_under_memory_pressure(self):
        from types import SimpleNamespace
        strategies = [{'id': f'Strategy{i}', 'name': f'Strategy{i}', 'sha256': 'abc'} for i in range(64)]
        memory = {'availableMB': 3072, 'totalMB': 16384, 'percent': 81}
        launched, clock = [], [1000.]
        def spawn(command, **kwargs):
            process = SimpleNamespace(code=None, pid=0)
            process.poll = lambda: process.code
            process.kill = lambda: setattr(process, 'code', -9)
            process.wait = lambda **_: process.code
            launched.append((command[-1], process))
            return process
        ticks = 0
        def advance(_):
            nonlocal ticks
            ticks += 1; clock[0] += 10
            if ticks == 1:
                self.assertEqual(len(launched), 1)
            elif ticks == 2:
                self.assertEqual(len(launched), 1, 'Do not multiply engines while the first is still loading')
                q.atomic(q.JOBS/(launched[0][0]+'.progress'), {'stage': 'backtesting'})
            elif ticks == 3:
                self.assertEqual(len(launched), 2)
                memory['availableMB'] = 200
                q.atomic(q.JOBS/(launched[1][0]+'.progress'), {'stage': 'backtesting'})
            elif ticks == 4:
                self.assertEqual(len(launched), 2, 'Low memory must prevent new workers')
                q.dispatch('cancel', {'job': parent['id']})
        with patch.dict(os.environ, {'DESK_QUANT_WORKERS': '0'}), patch.object(research, 'catalog', return_value=strategies), patch.object(q, 'memory_status', side_effect=lambda: dict(memory)), patch.object(q.os, 'cpu_count', return_value=8), patch.object(q.time, 'time', side_effect=lambda: clock[0]):
            parent = q.dispatch('submit', {**self.config, 'operation': 'batch'})
            self.assertTrue(parent['batch']['adaptive'])
            self.assertEqual(parent['batch']['total'], 64)
            with patch.object(q.subprocess, 'Popen', side_effect=spawn), patch.object(q.time, 'sleep', side_effect=advance):
                q.serve(ticks=6)
            report = q.dispatch('job', {'job': parent['id']})
            self.assertEqual(report['status'], 'cancelled')
            self.assertEqual(report['batch']['counts']['cancelled'], 64)

    def test_critical_memory_waits_without_launching_or_losing_jobs(self):
        with patch.dict(os.environ, {'DESK_QUANT_WORKERS': '0'}), patch.object(q, 'memory_status', return_value={'availableMB': 100, 'totalMB': 16384, 'percent': 99}):
            parent = q.dispatch('submit', {**self.config, 'operation': 'batch'})
            with patch.object(q.subprocess, 'Popen') as launch, patch.object(q.time, 'sleep'):
                q.serve(ticks=2)
            launch.assert_not_called()
            report = q.dispatch('job', {'job': parent['id']})
            self.assertEqual(report['batch']['counts']['queued'], 1)
            self.assertEqual(report['progress']['stage'], 'waiting-memory')

    def test_supervisor_times_out_a_worker_stuck_importing(self):
        from types import SimpleNamespace
        parent = self.submit()
        process = SimpleNamespace(code=None, pid=0)
        process.poll = lambda: process.code
        process.kill = lambda: setattr(process, 'code', -9)
        process.wait = lambda **_: process.code
        clock = [1000.]
        def advance(_): clock[0] += 181
        with patch.object(q.time, 'time', side_effect=lambda: clock[0]), patch.object(q.subprocess, 'Popen', return_value=process), patch.object(q.time, 'sleep', side_effect=advance):
            q.serve(ticks=2)
        self.assertEqual(q.dispatch('job', {'job': parent['id']})['status'], 'error')
        self.assertEqual(process.code, -9)

    def test_pk_mode_runs_only_selected_strategies_and_preserves_display_names(self):
        from types import SimpleNamespace
        strategies = [
            {'id': 's1', 'name': 'Champ', 'displayName': '守擂王牌', 'sha256': 'abc', 'requiredFeatures': ['technical']},
            {'id': 's2', 'name': 'Chall', 'displayName': '攻擂新星', 'sha256': 'def', 'requiredFeatures': []},
            {'id': 's3', 'name': 'Unused', 'displayName': '未选策略', 'sha256': 'ghi', 'requiredFeatures': []},
        ]
        with patch.object(research, 'catalog', return_value=strategies):
            parent = q.dispatch('submit', {**self.config, 'pkStrategies': ['s1', 's2'], 'operation': 'batch'})
            self.assertTrue(parent['batch']['pkMode'])
            self.assertEqual(parent['batch']['total'], 2)
            self.assertEqual([it['displayName'] for it in parent['batch']['items']], ['守擂王牌', '攻擂新星'])
            def execute(action, payload):
                ret = 150.0 if payload['strategy'] == 's2' else 100.0
                return {'summary': {'netReturn': ret, 'maxDrawdown': 15.0, 'finalEquity': 200 + ret * 2, 'winRate': 80.0, 'tradeCount': 20, 'curve': [{'time': 1, 'equity': 200}], 'trades': []}}
            def spawn(command, **kwargs):
                q.worker(command[-1])
                return SimpleNamespace(poll=lambda: 0, pid=0)
            with patch.object(research, 'dispatch', side_effect=execute), patch.object(q.subprocess, 'Popen', side_effect=spawn), patch.object(q.time, 'sleep'):
                q.serve(ticks=4)
        finished = q.dispatch('job', {'job': parent['id']})
        self.assertEqual(finished['status'], 'complete')
        self.assertTrue(finished['batch']['pkMode'])
        self.assertEqual(finished['batch']['counts']['complete'], 2)

    def test_pk_queues_every_selected_strategy_beyond_six(self):
        strategies = [{'id': f's{i}', 'name': f'Strategy{i}', 'sha256': 'abc'} for i in range(10)]
        selected = [s['id'] for s in reversed(strategies[1:])]
        with patch.object(research, 'catalog', return_value=strategies):
            parent = q.dispatch('submit', {**self.config, 'operation': 'batch', 'pkStrategies': selected + selected[:1]})
        self.assertEqual(parent['config']['pkStrategies'], selected)
        report = q.dispatch('job', {'job': parent['id']})['batch']
        self.assertEqual(report['counts']['queued'], len(selected))
        self.assertEqual([item['strategyId'] for item in report['items']], selected)

    def test_warm_slot_worker_reuses_alive_process_across_batch_entries_and_stops_when_idle(self):
        from types import SimpleNamespace
        with patch.dict(os.environ, {'DESK_QUANT_WORKERS': '1'}), patch.object(research, 'catalog', side_effect=self.batch_catalog):
            parent = q.dispatch('submit', {**self.config, 'operation': 'batch'})
            spawned = []
            slot_Holder = []

            def spawn(command, **kwargs):
                slot_id = kwargs['env']['DESK_QUANT_SLOT']
                first_id = command[-1]
                proc = SimpleNamespace(code=None, pid=12345)
                proc.poll = lambda: proc.code
                spawned.append(first_id)
                slot_Holder.append((slot_id, proc))
                q.atomic(q.JOBS / (first_id + '.result.json'), {'summary': {'netReturn': 10}})
                q._atomic_text(q.JOBS / (slot_id + '.slot_done'), first_id)
                return proc

            def advance(_):
                if not slot_Holder:
                    return
                slot_id, proc = slot_Holder[0]
                nxt = q.JOBS / (slot_id + '.slot_next')
                if nxt.exists():
                    cmd = nxt.read_text(encoding='utf-8').strip()
                    nxt.unlink()
                    if cmd == 'STOP':
                        proc.code = 0
                    else:
                        q.atomic(q.JOBS / (cmd + '.result.json'), {'summary': {'netReturn': 20}})
                        q._atomic_text(q.JOBS / (slot_id + '.slot_done'), cmd)

            with patch.object(q.subprocess, 'Popen', side_effect=spawn), patch.object(q.time, 'sleep', side_effect=advance):
                q.serve(ticks=6)
        self.assertEqual(len(spawned), 1, 'Single warm slot must execute all 3 batch entries with one Popen')
        finished = q.dispatch('job', {'job': parent['id']})
        self.assertEqual(finished['status'], 'complete')
        self.assertEqual(finished['batch']['counts']['complete'], 3)
        self.assertEqual(slot_Holder[0][1].code, 0, 'Warm worker must receive STOP when batch finishes')


if __name__ == '__main__': unittest.main(verbosity=2)
