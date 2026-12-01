package store

import "time"

// AppTraffic — трафик одной программы (за день или за период) в байтах.
type AppTraffic struct {
	Day      string // пусто в сводке за период
	App      string // имя процесса; пусто — не определено
	Up, Down int64
}

// AddAppTraffic прибавляет приращения по программам к счётчикам дня одной транзакцией.
func (s *Store) AddAppTraffic(day string, add map[string][2]int64) error {
	if len(add) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for app, v := range add {
		if _, err := tx.Exec(`INSERT INTO traffic_apps(day, app, up, down) VALUES(?,?,?,?)
ON CONFLICT(day, app) DO UPDATE SET up=up+excluded.up, down=down+excluded.down`, day, app, v[0], v[1]); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// AppTrafficSince возвращает сумму по программам за дни не раньше since (YYYY-MM-DD), больше скачавшие первыми.
func (s *Store) AppTrafficSince(since string, limit int) ([]AppTraffic, error) {
	rows, err := s.rd.Query(`SELECT app, SUM(up), SUM(down) FROM traffic_apps WHERE day >= ? GROUP BY app ORDER BY SUM(up)+SUM(down) DESC, app LIMIT ?`, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AppTraffic
	for rows.Next() {
		var a AppTraffic
		if err := rows.Scan(&a.App, &a.Up, &a.Down); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// PruneAppTraffic удаляет записи старше before (по строке даты).
func (s *Store) PruneAppTraffic(before time.Time) error {
	_, err := s.db.Exec(`DELETE FROM traffic_apps WHERE day < ?`, before.Format("2006-01-02"))
	return err
}

// ClearAppTraffic удаляет всю статистику по программам.
func (s *Store) ClearAppTraffic() error {
	_, err := s.db.Exec(`DELETE FROM traffic_apps`)
	return err
}
