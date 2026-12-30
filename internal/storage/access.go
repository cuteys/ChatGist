package storage

// UpsertWhitelistGroup 写入或覆盖白名单群组
func (s *Storage) UpsertWhitelistGroup(groupID, groupName, addedBy string, createdAt int64) error {
	s.mux.Lock()
	defer s.mux.Unlock()

	query := `
		INSERT OR REPLACE INTO WhitelistGroups (groupId, groupName, addedBy, createdAt)
		VALUES (?, ?, ?, ?)
	`
	_, err := s.db.Exec(query, groupID, groupName, addedBy, createdAt)
	return err
}

// DeleteWhitelistGroup 移出白名单群组
func (s *Storage) DeleteWhitelistGroup(groupID string) error {
	s.mux.Lock()
	defer s.mux.Unlock()

	_, err := s.db.Exec("DELETE FROM WhitelistGroups WHERE groupId = ?", groupID)
	return err
}

// ListWhitelistGroups 列出白名单群组，最新授权的排前面
func (s *Storage) ListWhitelistGroups() ([]*WhitelistGroup, error) {
	s.mux.RLock()
	defer s.mux.RUnlock()

	rows, err := s.db.Query("SELECT groupId, groupName, addedBy, createdAt FROM WhitelistGroups ORDER BY createdAt DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []*WhitelistGroup
	for rows.Next() {
		g := &WhitelistGroup{}
		if err := rows.Scan(&g.GroupID, &g.GroupName, &g.AddedBy, &g.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, g)
	}
	return list, rows.Err()
}

// UpsertAdmin 写入或覆盖管理员
func (s *Storage) UpsertAdmin(userID, userName, addedBy string, createdAt int64) error {
	s.mux.Lock()
	defer s.mux.Unlock()

	query := `
		INSERT OR REPLACE INTO Admins (userId, userName, addedBy, createdAt)
		VALUES (?, ?, ?, ?)
	`
	_, err := s.db.Exec(query, userID, userName, addedBy, createdAt)
	return err
}

// DeleteAdmin 移除管理员
func (s *Storage) DeleteAdmin(userID string) error {
	s.mux.Lock()
	defer s.mux.Unlock()

	_, err := s.db.Exec("DELETE FROM Admins WHERE userId = ?", userID)
	return err
}

// ListAdmins 列出管理员，最新授权的排前面
func (s *Storage) ListAdmins() ([]*Admin, error) {
	s.mux.RLock()
	defer s.mux.RUnlock()

	rows, err := s.db.Query("SELECT userId, userName, addedBy, createdAt FROM Admins ORDER BY createdAt DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []*Admin
	for rows.Next() {
		a := &Admin{}
		if err := rows.Scan(&a.UserID, &a.UserName, &a.AddedBy, &a.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, a)
	}
	return list, rows.Err()
}
