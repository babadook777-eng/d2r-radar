package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"d2rradar/internal/reader"
)

type codedError struct {
	code string
	msg  string
}

func (e codedError) Error() string     { return e.msg }
func (e codedError) ErrorCode() string { return e.code }

type multiSessionSnapshotter struct {
	*fakeSnapshotter
	sessions []reader.SessionSnapshot
}

func (m *multiSessionSnapshotter) Sessions() []reader.SessionSnapshot { return m.sessions }

func TestWorkerLastErrorCodeFromCodedErrorAndFallback(t *testing.T) {
	f := &fakeSnapshotter{behaviors: []fakeResult{
		{err: codedError{code: "process_not_found", msg: `open C:\secret\pid.dll handle=0x123 failed`}},
		{err: errors.New("plain failure")},
		{err: codedError{code: "", msg: "empty code"}},
		{snap: reader.Snapshot{SnapshotID: 4, MainPlayer: &reader.Unit{UnitID: 7}}},
	}}
	w := NewWorker(f, time.Hour)
	defer w.Close()
	ctx := context.Background()

	w.poll(ctx)
	st := w.Status()
	if st.LastErrorCode != "process_not_found" {
		t.Fatalf("coded LastErrorCode = %q, want process_not_found", st.LastErrorCode)
	}
	if st.LastError != genericLastError {
		t.Fatalf("LastError must stay generic, got %q", st.LastError)
	}
	b, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["lastErrorCode"] != "process_not_found" {
		t.Fatalf("JSON lastErrorCode = %v, want process_not_found", m["lastErrorCode"])
	}

	w.poll(ctx)
	if st := w.Status(); st.LastErrorCode != "core_read_failed" {
		t.Fatalf("uncoded LastErrorCode = %q, want core_read_failed", st.LastErrorCode)
	}

	w.poll(ctx)
	if st := w.Status(); st.LastErrorCode != "core_read_failed" {
		t.Fatalf("empty coded LastErrorCode = %q, want core_read_failed", st.LastErrorCode)
	}

	w.poll(ctx)
	st = w.Status()
	if st.LastErrorCode != "" || st.LastError != "" || !st.Attached || st.Stale {
		t.Fatalf("recovered status = %+v, want cleared error code and healthy attached", st)
	}
	b, _ = json.Marshal(st)
	m = map[string]any{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["lastErrorCode"]; ok {
		t.Fatalf("lastErrorCode must be omitted when empty: %s", b)
	}
}

func TestWorkerNoMainPlayerSetsCodeKeepingHealthySemantics(t *testing.T) {
	f := &fakeSnapshotter{behaviors: []fakeResult{
		{snap: reader.Snapshot{SnapshotID: 1, MainPlayer: nil}},
	}}
	w := NewWorker(f, time.Hour)
	defer w.Close()

	w.poll(context.Background())
	st := w.Status()
	if st.LastErrorCode != "no_main_player" {
		t.Fatalf("LastErrorCode = %q, want no_main_player", st.LastErrorCode)
	}
	if !st.Attached || st.Stale || st.LastError != "" || w.Snapshot() == nil {
		t.Fatalf("no_main_player must keep attached/fresh semantics: %+v", st)
	}
}

func TestWorkerSessionsForwardsOptionalInterface(t *testing.T) {
	plain := NewWorker(&fakeSnapshotter{}, time.Hour)
	defer plain.Close()
	if got := plain.Sessions(); got != nil {
		t.Fatalf("Sessions without support = %+v, want nil", got)
	}

	want := []reader.SessionSnapshot{
		{
			ProcessID:   101,
			Build:       "3.4.95041",
			FileVersion: "3.4.95041",
			Primary:     true,
			Snapshot:    reader.Snapshot{SnapshotID: 9, Build: "3.4.95041"},
		},
	}
	multi := NewWorker(&multiSessionSnapshotter{
		fakeSnapshotter: &fakeSnapshotter{},
		sessions:        want,
	}, time.Hour)
	defer multi.Close()
	got := multi.Sessions()
	if len(got) != 1 || got[0].ProcessID != 101 || !got[0].Primary || got[0].Snapshot.SnapshotID != 9 {
		t.Fatalf("forwarded Sessions = %+v, want %+v", got, want)
	}
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var decoded []map[string]any
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"processId", "build", "fileVersion", "primary", "snapshot"} {
		if _, ok := decoded[0][k]; !ok {
			t.Fatalf("SessionSnapshot JSON missing %q: %s", k, b)
		}
	}
}
