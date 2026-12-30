package storage

// IncrementUsage 在未达上限时原子自增当日命令用量，已达上限时返回 sql.ErrNoRows
func (s *Storage) IncrementUsage(userID, date, command string, limit int) (int, error) {
	s.mux.Lock()
	defer s.mux.Unlock()

	query := `
		INSERT INTO UserUsage (userId, date, command, count)
		VALUES (?, ?, ?, 1)
		ON CONFLICT(userId, date, command)
		DO UPDATE SET count = count + 1
		WHERE count < ?
		RETURNING count
	`
	var count int
	err := s.db.QueryRow(query, userID, date, command, limit).Scan(&count)
	return count, err
}

// GetUsageCount 读取当日单个命令的已用次数
func (s *Storage) GetUsageCount(userID, date, command string) (int, error) {
	s.mux.RLock()
	defer s.mux.RUnlock()

	var count int
	err := s.db.QueryRow("SELECT count FROM UserUsage WHERE userId = ? AND date = ? AND command = ?", userID, date, command).Scan(&count)
	return count, err
}

// GetUsageByCommand 读取当日各命令的已用次数
func (s *Storage) GetUsageByCommand(userID, date string) (map[string]int, error) {
	s.mux.RLock()
	defer s.mux.RUnlock()

	rows, err := s.db.Query("SELECT command, count FROM UserUsage WHERE userId = ? AND date = ?", userID, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	usage := make(map[string]int)
	for rows.Next() {
		var cmd string
		var count int
		if err := rows.Scan(&cmd, &count); err != nil {
			return nil, err
		}
		usage[cmd] = count
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return usage, nil
}

// DeleteUsageBefore 清理指定日期之前的用量记录
func (s *Storage) DeleteUsageBefore(cutoffDate string) error {
	s.mux.Lock()
	defer s.mux.Unlock()

	_, err := s.db.Exec("DELETE FROM UserUsage WHERE date < ?", cutoffDate)
	return err
}
