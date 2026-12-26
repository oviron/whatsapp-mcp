package main

import "testing"

// Going back to a bridge with the previous index must make it rebuild that index: it missed
// everything written in between, whether or not this build has FTS5.
func TestStartForgetsPreviousIndexState(t *testing.T) {
	s := setupChatStore(t)
	mustExec(t, s, `CREATE TABLE message_fts_state (id INTEGER PRIMARY KEY, last_rowid INTEGER NOT NULL, ready INTEGER NOT NULL)`)
	mustExec(t, s, `INSERT INTO message_fts_state VALUES (1, 0, 1)`)
	mustExec(t, s, `CREATE TRIGGER messages_fts_insert AFTER INSERT ON messages BEGIN SELECT 1; END`)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := NewMessageStore()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if n := countRows(t, s, `SELECT COUNT(*) FROM sqlite_master WHERE name IN ('message_fts_state', 'messages_fts_insert')`); n != 0 {
		t.Fatalf("%d objects of the previous index are left", n)
	}
}
