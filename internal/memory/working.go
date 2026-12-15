package memory

import "fmt"

// ---------- short-term memory ----------

// Window is the rolling short-term memory of raw observations.
type Window struct {
	Size  int
	Items []string
}

func (w *Window) Push(s string) {
	w.Items = append(w.Items, s)
	if len(w.Items) > w.Size {
		w.Items = w.Items[len(w.Items)-w.Size:]
	}
}

func (s *Store) RecordWorking(turn int, verb, arg, result string) {
	s.Window.Push(fmt.Sprintf("t%d %s(%s) -> %s", turn, verb, arg, result))
	_, _ = s.DB.Exec(`INSERT INTO working(session_id,turn,ts,verb,arg,result) VALUES (?,?,?,?,?,?)`, s.SessionID, turn, now(), verb, arg, result)
}

// RecordThought persists a turn's public field note; private model reasoning is never
// persisted because callers no longer have access to it. The legacy column stays in the
// schema for backwards-compatibility with older databases but is always written as "".
func (s *Store) RecordThought(turn int, thought string) {
	_, _ = s.DB.Exec(`INSERT INTO thoughts(session_id,turn,ts,thought,reasoning) VALUES (?,?,?,?,?)`, s.SessionID, turn, now(), thought, "")
}
