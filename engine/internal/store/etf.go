package store

import "database/sql"

func (s *Store) ETFSnapshot(symbol string) (string, error) {
	var data string
	err := s.db.QueryRow("SELECT value FROM settings WHERE key = ?", "etf_flow_v1_"+symbol).Scan(&data)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return data, err
}

func (s *Store) SaveETFSnapshot(symbol, data string) error {
	return s.setSetting("etf_flow_v1_"+symbol, data)
}
