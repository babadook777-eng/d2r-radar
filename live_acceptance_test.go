package d2rradar

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"d2rradar/internal/profile"
	"d2rradar/internal/reader"
)

// TestLiveReadOnlyCharacterSnapshot is an opt-in live acceptance check against an
// already running, explicitly identified D2R process. It never starts, attaches by
// name implicitly, or terminates any process; reader.Close only closes our handle.
//
// Run:
//
//	set D2RRADAR_LIVE_PID=<pid>
//	set D2RRADAR_LIVE_CHARACTER=<name>
//	go test -mod=readonly -run TestLiveReadOnlyCharacterSnapshot -v .
func TestLiveReadOnlyCharacterSnapshot(t *testing.T) {
	pidStr := strings.TrimSpace(os.Getenv("D2RRADAR_LIVE_PID"))
	character := strings.TrimSpace(os.Getenv("D2RRADAR_LIVE_CHARACTER"))
	if pidStr == "" && character == "" {
		t.Skip("live test skipped: set D2RRADAR_LIVE_PID and D2RRADAR_LIVE_CHARACTER to opt in")
	}
	if pidStr == "" || character == "" {
		t.Fatal("both D2RRADAR_LIVE_PID and D2RRADAR_LIVE_CHARACTER must be set together")
	}
	pid64, err := strconv.ParseUint(pidStr, 10, 32)
	if err != nil || pid64 == 0 {
		t.Fatalf("invalid explicit PID %q", pidStr)
	}
	profilePath := strings.TrimSpace(os.Getenv("D2RRADAR_LIVE_PROFILE"))
	if profilePath == "" {
		profilePath = "profiles/3.4.95041.runtime.json"
	}
	p, err := profile.Load(profilePath)
	if err != nil {
		t.Fatalf("load profile: %v", err)
	}
	r, err := reader.New(p, character, uint32(pid64))
	if err != nil {
		t.Fatalf("new reader: %v", err)
	}
	defer r.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	snap, err := r.Snapshot(ctx, []uint32{0}, 32)
	if err != nil {
		t.Fatalf("live read-only snapshot failed for PID %d: %v", pid64, err)
	}
	if snap.Build != p.Build {
		t.Fatalf("snapshot build = %s, profile build = %s", snap.Build, p.Build)
	}
	if snap.MainPlayer == nil {
		t.Fatalf("mainPlayer is nil; expected character %q (warnings: %v)", character, snap.Warnings)
	}
	if !strings.EqualFold(snap.MainPlayer.Name, character) {
		t.Fatalf("mainPlayer name = %q, requested character = %q", snap.MainPlayer.Name, character)
	}
	t.Logf("live OK: pid=%d character=%s level=%d life=%d/%d area=%d warnings=%d",
		pid64, snap.MainPlayer.Name, snap.MainPlayer.Level, snap.MainPlayer.Life, snap.MainPlayer.MaxLife, snap.MainPlayer.Area, len(snap.Warnings))
}
