package scheduler

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/config"
	"github.com/robfig/cron/v3"
)

type SetInput struct {
	RoomID   string              `json:"room_id,omitempty" jsonschema:"Stable aicat Room ID. Optional inside a Room session (defaults to the current Room)."`
	ID       string              `json:"id" jsonschema:"Stable schedule ID using lowercase letters, digits, underscore or hyphen."`
	Schedule config.ScheduleSpec `json:"schedule" jsonschema:"Schedule definition. Set exactly one of at or cron."`
}

type RoomInput struct {
	RoomID string `json:"room_id,omitempty" jsonschema:"Stable aicat Room ID. Optional inside a Room session (defaults to the current Room)."`
}

type DeleteInput struct {
	RoomID string `json:"room_id,omitempty" jsonschema:"Stable aicat Room ID. Optional inside a Room session (defaults to the current Room)."`
	ID     string `json:"id" jsonschema:"Schedule ID to delete."`
}

type Occurrence struct {
	ScheduleID   string `json:"schedule_id"`
	Name         string `json:"name"`
	Prompt       string `json:"prompt"`
	ScheduledFor string `json:"scheduled_for"`
}

type View struct {
	SetInput
	NextRun *time.Time `json:"next_run,omitempty"`
}

type registration struct {
	cronID cron.EntryID
	timer  *time.Timer
}

type Service struct {
	home        string
	check       func(context.Context, string) error
	deliver     func(context.Context, string, Occurrence) error
	mu          sync.Mutex
	onChange    func()
	engine      *cron.Cron
	jobs        map[string]*registration
	definitions map[string]config.Schedule
	ctx         context.Context
	closed      bool
}

func key(room, id string) string { return room + "/" + id }

func (s *Service) OnChange(fn func()) { s.mu.Lock(); s.onChange = fn; s.mu.Unlock() }

func (s *Service) notify() {
	s.mu.Lock()
	fn := s.onChange
	s.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func Open(home string, check func(context.Context, string) error, deliver func(context.Context, string, Occurrence) error) (*Service, error) {
	cfg, err := config.Load(home)
	if err != nil {
		return nil, err
	}
	if cfg.Schedules == nil {
		cfg.Schedules = map[string]config.Schedule{}
	}
	for k, def := range cfg.Schedules {
		if !config.ValidRoomID(def.RoomID) || !strings.HasPrefix(k, def.RoomID+"/") || !config.ValidScheduleID(strings.TrimPrefix(k, def.RoomID+"/")) {
			slog.Error("invalid schedule binding skipped", "schedule", k)
			delete(cfg.Schedules, k)
		}
	}
	return &Service{home: home, check: check, deliver: deliver, engine: cron.New(), jobs: map[string]*registration{}, definitions: cfg.Schedules}, nil
}

func (s *Service) update(fn func() (View, bool, error)) (View, error) {
	s.mu.Lock()
	view, changed, err := fn()
	s.mu.Unlock()
	if err == nil && changed {
		s.notify()
	}
	return view, err
}

func (s *Service) Set(ctx context.Context, in SetInput) (View, error) {
	return s.update(func() (View, bool, error) { return s.setLocked(ctx, in) })
}

func (s *Service) SetEnabled(ctx context.Context, roomID, id string, enabled bool) (View, error) {
	if !config.ValidRoomID(roomID) || !config.ValidScheduleID(id) {
		return View{}, errors.New("无效 room_id 或定时任务 id")
	}
	return s.update(func() (View, bool, error) {
		def, ok := s.definitions[key(roomID, id)]
		if !ok {
			return View{}, false, errors.New("定时任务不存在")
		}
		def.Spec.Enabled = enabled
		return s.setLocked(ctx, SetInput{RoomID: roomID, ID: id, Schedule: def.Spec})
	})
}

func (s *Service) setLocked(ctx context.Context, in SetInput) (View, bool, error) {
	if !config.ValidRoomID(in.RoomID) || !config.ValidScheduleID(in.ID) {
		return View{}, false, errors.New("需要有效 room_id 和由小写字母、数字、下划线或连字符组成的 id（最多 64 字符）")
	}
	if err := ctx.Err(); err != nil {
		return View{}, false, err
	}
	if s.closed {
		return View{}, false, errors.New("定时服务已停止")
	}
	now := time.Now()
	next, err := in.Schedule.Next(now)
	if err != nil {
		return View{}, false, err
	}
	if in.Schedule.Enabled {
		if in.Schedule.At != "" && !next.After(now) {
			return View{}, false, errors.New("单次任务的 at 必须在未来")
		}
		if err := s.check(ctx, in.RoomID); err != nil {
			return View{}, false, err
		}
	}
	k, def := key(in.RoomID, in.ID), config.Schedule{RoomID: in.RoomID, Spec: in.Schedule}
	if old, ok := s.definitions[k]; ok && old == def {
		return s.view(k), false, nil
	} else if !ok && len(s.definitions) >= 1000 {
		return View{}, false, errors.New("最多保存 1000 个定时任务")
	}
	if err = config.SetSchedule(s.home, k, &def); err != nil {
		return View{}, false, err
	}
	s.definitions[k] = def
	if err = s.install(k); err != nil {
		return View{}, false, err
	}
	return s.view(k), true, nil
}

func (s *Service) ListAll(ctx context.Context) ([]View, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	result := make([]View, 0, len(s.definitions))
	for k := range s.definitions {
		result = append(result, s.view(k))
	}
	s.mu.Unlock()
	slices.SortFunc(result, func(a, b View) int {
		return cmp.Or(cmp.Compare(a.RoomID, b.RoomID), cmp.Compare(a.ID, b.ID))
	})
	return result, nil
}

func (s *Service) List(ctx context.Context, in RoomInput) ([]View, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !config.ValidRoomID(in.RoomID) {
		return nil, errors.New("无效 room_id")
	}
	all, err := s.ListAll(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(v View) bool { return v.RoomID != in.RoomID }), nil
}

func (s *Service) Delete(ctx context.Context, in DeleteInput) (map[string]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !config.ValidRoomID(in.RoomID) || !config.ValidScheduleID(in.ID) {
		return nil, errors.New("无效 room_id 或定时任务 id")
	}
	k := key(in.RoomID, in.ID)
	s.mu.Lock()
	err := config.SetSchedule(s.home, k, nil)
	var existed bool
	if err == nil {
		s.remove(k)
		_, existed = s.definitions[k]
		delete(s.definitions, k)
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if existed {
		s.notify()
	}
	return map[string]string{"id": in.ID, "status": "deleted"}, nil
}

func (s *Service) view(k string) View {
	def := s.definitions[k]
	v := View{SetInput: SetInput{RoomID: def.RoomID, ID: strings.TrimPrefix(k, def.RoomID+"/"), Schedule: def.Spec}}
	if job := s.jobs[k]; job != nil {
		next := s.engine.Entry(job.cronID).Next.UTC()
		if job.timer != nil {
			next, _ = time.Parse(time.RFC3339Nano, def.Spec.At)
		}
		if !next.IsZero() {
			v.NextRun = &next
		}
	}
	return v
}

func (s *Service) remove(k string) {
	if job := s.jobs[k]; job != nil {
		if job.timer != nil {
			job.timer.Stop()
		} else {
			s.engine.Remove(job.cronID)
		}
		delete(s.jobs, k)
	}
}

func (s *Service) install(k string) error {
	s.remove(k)
	def := s.definitions[k]
	if s.ctx == nil || !def.Spec.Enabled {
		return nil
	}
	if _, err := def.Spec.Next(time.Now()); err != nil {
		return err
	}
	job := &registration{}
	if def.Spec.At != "" {
		at, _ := time.Parse(time.RFC3339Nano, def.Spec.At)
		if !at.After(time.Now()) {
			return nil
		}
		job.timer = time.AfterFunc(time.Until(at), func() { s.fire(k, job) })
	} else {
		id, err := s.engine.AddFunc("CRON_TZ="+def.Spec.Timezone+" "+def.Spec.Cron, func() { s.fire(k, job) })
		if err != nil {
			return err
		}
		job.cronID = id
	}
	s.jobs[k] = job
	return nil
}

func (s *Service) Run(ctx context.Context) {
	s.mu.Lock()
	s.ctx = ctx
	for k := range s.definitions {
		if err := s.install(k); err != nil {
			slog.Error("schedule registration failed", "schedule", k, "error", err)
		}
	}
	s.engine.Start()
	s.mu.Unlock()
	<-ctx.Done()
	s.mu.Lock()
	s.closed = true
	for k := range s.jobs {
		s.remove(k)
	}
	s.mu.Unlock()
	<-s.engine.Stop().Done()
}

func (s *Service) fire(k string, job *registration) {
	s.mu.Lock()
	if s.closed || s.ctx.Err() != nil || s.jobs[k] != job {
		s.mu.Unlock()
		return
	}
	ctx, def, consumed := s.ctx, s.definitions[k], false
	scheduledFor := s.engine.Entry(job.cronID).Prev
	if def.Spec.At != "" {
		scheduledFor, _ = time.Parse(time.RFC3339Nano, def.Spec.At)
		s.remove(k)
		def.Spec.Enabled = false
		if err := config.SetSchedule(s.home, k, &def); err != nil {
			s.mu.Unlock()
			slog.Error("one-shot schedule consume failed", "schedule", k, "error", err)
			return
		}
		s.definitions[k], consumed = def, true
	}
	s.mu.Unlock()
	if consumed {
		s.notify()
	}
	occ := Occurrence{ScheduleID: strings.TrimPrefix(k, def.RoomID+"/"), Name: def.Spec.Name, Prompt: def.Spec.Prompt, ScheduledFor: scheduledFor.UTC().Format(time.RFC3339Nano)}
	if err := s.deliver(ctx, def.RoomID, occ); err != nil {
		slog.Warn("scheduled message skipped", "schedule", k, "error", err)
	}
}
