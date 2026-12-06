package chat

import "testing"

func TestSendAndPersist(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	s, err := svc.SendMessage("", "hello world")
	if err != nil || len(s.Messages) != 2 || s.Messages[1].Role != RoleAssistant {
		t.Fatalf("bad send: %v %+v", err, s)
	}
	s2, err := svc.SendMessage(s.ID, "again")
	if err != nil || len(s2.Messages) != 4 {
		t.Fatalf("bad follow-up: %v", err)
	}
	list, _ := svc.ListSessions()
	if len(list) != 1 || list[0].Count != 4 {
		t.Fatalf("bad list: %+v", list)
	}
	if err := svc.DeleteSession(s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetSession(s.ID); err != ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}
