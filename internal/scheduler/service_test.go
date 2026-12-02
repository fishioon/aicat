package scheduler

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/fishioon/aicat/internal/config"
)

func TestListAllSetEnabledAndOnChange(t *testing.T) {
	home := t.TempDir()
	svc, err := Open(home, func(context.Context, string) error { return nil }, func(context.Context, string, Occurrence) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		svc.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	changes := 0
	svc.OnChange(func() { changes++ })

	roomA := strings.Repeat("a", 64)
	roomB := strings.Repeat("b", 64)
	inputs := []SetInput{
		{RoomID: roomB, ID: "daily", Schedule: config.ScheduleSpec{Name: "Daily", Prompt: "Ping", Cron: "0 9 * * *", Timezone: "Asia/Shanghai", Enabled: true}},
		{RoomID: roomA, ID: "evening", Schedule: config.ScheduleSpec{Name: "Evening", Prompt: "Check", Cron: "0 20 * * *", Timezone: "Asia/Shanghai", Enabled: true}},
		{RoomID: roomA, ID: "morning", Schedule: config.ScheduleSpec{Name: "Morning", Prompt: "Stretch", Cron: "0 8 * * *", Timezone: "Asia/Shanghai", Enabled: true}},
	}
	for _, in := range inputs {
		if _, err := svc.Set(ctx, in); err != nil {
			t.Fatalf("Set(%s/%s): %v", in.RoomID, in.ID, err)
		}
	}
	if changes != 3 {
		t.Fatalf("changes = %d, want 3", changes)
	}

	all, err := svc.ListAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 || all[0].RoomID != roomA || all[0].ID != "evening" || all[1].ID != "morning" || all[2].RoomID != roomB {
		t.Fatalf("unexpected ListAll order: %+v", all)
	}

	view, err := svc.SetEnabled(ctx, roomA, "morning", false)
	if err != nil {
		t.Fatal(err)
	}
	if view.Schedule.Enabled || view.NextRun != nil {
		t.Fatalf("expected disabled view without next_run, got %+v", view)
	}
	if changes != 4 {
		t.Fatalf("changes = %d, want 4", changes)
	}

	view, err = svc.SetEnabled(ctx, roomA, "morning", true)
	if err != nil {
		t.Fatal(err)
	}
	if !view.Schedule.Enabled || view.NextRun == nil || !view.NextRun.After(time.Now().Add(-time.Minute)) {
		t.Fatalf("expected enabled view with next_run, got %+v", view)
	}
	if changes != 5 {
		t.Fatalf("changes = %d, want 5", changes)
	}

	if _, err := svc.SetEnabled(ctx, roomA, "missing", false); err == nil {
		t.Fatal("expected error for missing schedule")
	}

	if _, err := svc.Delete(ctx, DeleteInput{RoomID: roomB, ID: "daily"}); err != nil {
		t.Fatal(err)
	}
	if changes != 6 {
		t.Fatalf("changes = %d, want 6", changes)
	}
}
