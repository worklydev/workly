package sqlstore

import "testing"

func BenchmarkRebind500(b *testing.B) {
	s := &Store{opts: Options{Postgres: true}}
	q := s.insertTasksQuery(500)
	for b.Loop() {
		_ = s.rebind(q)
	}
}
