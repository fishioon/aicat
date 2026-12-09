package messages

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/config"
)

type Task struct {
	Settings             config.RoomSettings `json:"settings"`
	ConfigurationVersion string              `json:"configurationVersion"`
	ID                   string              `json:"id"`
	Account              string              `json:"account"`
	Source               string              `json:"source"`
	Room                 string              `json:"room"`
	Log                  string              `json:"log"`
	Status               string              `json:"status"`
	Error                string              `json:"error,omitempty"`
	CreatedAt            string              `json:"createdAt"`
	Trigger              Message             `json:"trigger"`
}

type Dispatcher struct {
	ctx         context.Context
	rooms       *roomStore
	id          string
	notify      func()
	isConnected func() bool
	options     DispatcherOptions
	runner      *agent.Runner
	ownsRunner  bool
	mu          sync.Mutex
	active      map[string]chan struct{}
	wg          sync.WaitGroup
	done        chan struct{}
	wake        chan struct{}
	source      string
}

func newDispatcher(ctx context.Context, c *Channel) *Dispatcher {
	credentials, _ := c.credentials()
	return dispatcherForRooms(ctx, c.rooms, DispatcherOptions{Runner: c.runner, SelfID: c.selfID(), Source: c.source(credentials.AccountID), Connected: func() bool { c.mu.Lock(); defer c.mu.Unlock(); return c.account != nil && c.state.Phase == "connected" }, Changed: c.changed})
}

func (d *Dispatcher) Enqueue(source string, record Record) {
	d.enqueueRoom(source, []*Record{&record}, "")
}

func (d *Dispatcher) enqueueRoom(source string, records []*Record, batch string) {
	if !slices.ContainsFunc(records, func(record *Record) bool { return !record.Event.Data.Historical }) {
		return
	}
	room := records[0].Event.Data.RoomID
	dir := d.rooms.directory(source, room)
	settings, settingsErr := d.rooms.readSettings(filepath.Base(dir))
	if settingsErr == nil && !settings.Automatic {
		return
	}
	raw, _ := json.Marshal(settings)
	version := digest(raw)
	maxAge := 10 * time.Minute
	if cfg, err := config.Load(d.rooms.home); err == nil {
		maxAge, _ = cfg.TriggerMaxAge()
	}
	var tasks []queuedTask
	for _, record := range records {
		message := record.Event.Data
		if message.Historical {
			continue
		}
		var timestamp time.Time
		if message.Time != nil {
			timestamp = time.UnixMilli(*message.Time)
		} else {
			var err error
			timestamp, err = time.Parse(time.RFC3339Nano, record.Event.Time)
			if err != nil {
				continue
			}
		}
		age := time.Since(timestamp)
		if age > maxAge || age < -time.Minute {
			slog.Info("message outside trigger window not dispatched", "channel", d.id, "room", room, "message", message.ID, "age", age.Round(time.Second).String(), "maxAge", maxAge.String())
			continue
		}
		if settingsErr == nil && !shouldTrigger(settings.Trigger, message, d.options.SelfID) {
			continue
		}
		task := Task{ID: record.ID, Account: d.id, Source: source, Room: room, Log: filepath.Join(dir, "context", "messages.log"),
			Status: "pending", CreatedAt: record.RecordedAt, Trigger: message, Settings: settings, ConfigurationVersion: version}
		if settingsErr != nil {
			task.Status, task.Error = "failed", settingsErr.Error()
		}
		tasks = append(tasks, queuedTask{task: task, dir: dir, batch: batch})
	}
	if len(tasks) > 0 {
		d.rooms.tasks.save(tasks...)
		d.Signal()
	}
}

func (d *Dispatcher) Signal() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

func (d *Dispatcher) Run() {
	defer close(d.done)
	d.scan()
	for {
		select {
		case <-d.ctx.Done():
			return
		case <-d.wake:
			d.scan()
		}
	}
}

func (d *Dispatcher) connected() bool { return d.isConnected() }

func (d *Dispatcher) scan() {
	store := d.rooms.tasks
	if !d.connected() {
		return
	}
	for _, item := range store.selectTasks(d.source, "", "pending") {
		dir := item.dir
		d.mu.Lock()
		if d.active[dir] != nil {
			select {
			case d.active[dir] <- struct{}{}:
			default:
			}
		} else if d.ctx.Err() == nil {
			d.active[dir] = make(chan struct{}, 1)
			d.wg.Add(1)
			go func() {
				defer d.wg.Done()
				defer func() { d.mu.Lock(); delete(d.active, dir); d.mu.Unlock(); d.Signal() }()
				d.process(dir)
			}()
		}
		d.mu.Unlock()
	}
}

func (d *Dispatcher) pending(dir string) []queuedTask {
	tasks := d.rooms.tasks.selectTasks(d.source, dir, "pending")
	for i := 1; i < len(tasks); i++ {
		if tasks[i].batch != tasks[0].batch {
			return tasks[:i]
		}
	}
	return tasks
}

func (d *Dispatcher) saveTasks(tasks []queuedTask, status string, cause error) {
	for _, item := range tasks {
		item.task.Status = status
		item.task.Error = ""
		if cause != nil {
			item.task.Error = cause.Error()
		}
		d.rooms.tasks.save(item)
		if cause != nil {
			slog.Error("message task failed", "channel", d.id, "task", item.task.ID, "status", status, "message", item.task.Trigger.ID, "localID", item.task.Trigger.LocalID, "room", item.task.Room, "error", cause)
		} else {
			slog.Info("message task updated", "channel", d.id, "task", item.task.ID, "status", status, "message", item.task.Trigger.ID, "localID", item.task.Trigger.LocalID, "room", item.task.Room)
		}
	}
	d.notify()
}

func (d *Dispatcher) process(dir string) {
	d.mu.Lock()
	wake := d.active[dir]
	d.mu.Unlock()
	for d.ctx.Err() == nil && d.connected() {
		tasks := d.pending(dir)
		if len(tasks) == 0 {
			return
		}
		settings, settingsErr := d.rooms.readSettings(filepath.Base(dir))
		raw, _ := json.Marshal(settings)
		version := digest(raw)
		valid := tasks[:0]
		for _, item := range tasks {
			if settingsErr != nil {
				d.saveTasks([]queuedTask{item}, "failed", settingsErr)
			} else if !settings.Automatic || !shouldTrigger(settings.Trigger, item.task.Trigger, d.options.SelfID) {
				d.saveTasks([]queuedTask{item}, "skipped", nil)
			} else if item.task.Trigger.ID == "" || item.task.Trigger.RoomID != item.task.Room {
				d.saveTasks([]queuedTask{item}, "failed", errors.New("旧格式任务缺少完整触发消息，请重新发送"))
			} else {
				item.task.Settings = settings
				item.task.ConfigurationVersion = version
				valid = append(valid, item)
			}
		}
		tasks = valid
		if len(tasks) == 0 {
			return
		}
		d.saveTasks(tasks, "running", nil)
		session, err := d.session(dir, tasks[0].task)
		if err != nil {
			d.saveTasks(tasks, "failed", err)
			continue
		}
		ctx, cancel := context.WithTimeout(d.ctx, 30*time.Minute)
		done := make(chan error, 1)
		started := make(chan struct{})
		first := tasks[0].task
		go func() {
			done <- session.Turn(ctx, first.Trigger.ID, triggerPrompt(tasks, d.options.SelfID), started)
		}()
		ready := false
		finished := false
		for !finished {
			select {
			case <-started:
				ready = true
				started = nil
				select {
				case wake <- struct{}{}:
				default:
				}
			case <-wake:
				steerable, canSteer := session.(agent.Steerable)
				if !ready || !canSteer {
					continue
				}
				next := d.pending(dir)
				if len(next) == 0 {
					continue
				}
				end := 0
				for end < len(next) && next[end].task.ConfigurationVersion == first.ConfigurationVersion {
					end++
				}
				next = next[:end]
				if len(next) == 0 {
					continue
				}
				d.saveTasks(next, "running", nil)
				err = steerable.Steer(ctx, triggerPrompt(next, d.options.SelfID))
				if err == nil {
					tasks = append(tasks, next...)
					d.Signal()
				} else if errors.Is(err, agent.ErrTurnEnded) {
					d.saveTasks(next, "pending", nil)
				} else {
					d.saveTasks(next, "unknown", err)
				}
			case err = <-done:
				status := "completed"
				if err != nil {
					status = "failed"
				}
				if d.ctx.Err() != nil || errors.Is(err, agent.ErrUnknown) {
					status = "unknown"
				}
				d.saveTasks(tasks, status, err)
				finished = true
			}
		}
		cancel()
		session.Close()
	}
}

func (d *Dispatcher) session(dir string, task Task) (agent.Session, error) {
	stableRoomID := filepath.Base(dir)
	instructions := "roomid: " + stableRoomID + "\n" + roomInstructions
	if task.Settings.Trigger.Proactive.Enabled {
		instructions += "\n" + proactiveInstructions
	}
	if task.Settings.Prompt != "" {
		instructions += "\nRoom prompt:\n" + task.Settings.Prompt
	}
	cfg, err := config.Load(d.rooms.home)
	if err != nil {
		return nil, err
	}
	record, err := readRoomRecord(d.rooms.home, stableRoomID)
	if err != nil {
		return nil, err
	}
	var previous agent.SessionState
	if record.Runtime != nil {
		previous = *record.Runtime
	}
	presentation, err := readPresentation(d.rooms.home, stableRoomID)
	if err != nil {
		return nil, err
	}
	session, next, err := d.runner.Open(d.ctx, cfg.MessageExecution, agent.RoomSession{
		Workspace: dir, Agent: task.Settings.Agent, Model: task.Settings.Model, Instructions: instructions,
		Context: roomContextInput(task.Settings.Context), HasContext: len(task.Settings.Context) > 0,
		HeaderServers: cfg.RoomHeaderServerNames(), Headers: roomHeaders(record, task.Trigger, presentation),
	}, previous)
	if err != nil {
		return nil, err
	}
	if previous != next {
		if _, err = d.rooms.updateRecord(stableRoomID, func(record *RoomRecord) error { record.Runtime = &next; return nil }); err != nil {
			session.Close()
			return nil, err
		}
	}
	return session, nil
}

func roomHeaders(record RoomRecord, trigger Message, presentation RoomPresentation) map[string]string {
	headers := map[string]string{
		"X-Aicat-Room":          record.ID,
		"X-Aicat-Room-Kind":     trigger.RoomType,
		"X-Aicat-Channel":       record.Channel,
		"X-Aicat-Scope":         record.Source,
		"X-Aicat-Peer":          "",
		"X-Aicat-Peer-Identity": "",
		"X-Aicat-Peer-Profile":  "",
	}
	if trigger.RoomType == "direct" && !trigger.Self && trigger.From != "" {
		headers["X-Aicat-Peer"] = trigger.From
		if person, ok := presentation.Members[trigger.From]; ok {
			raw, _ := json.Marshal(person)
			headers["X-Aicat-Peer-Profile"] = base64.RawURLEncoding.EncodeToString(raw)
		}
		if identity := trigger.SenderIdentity; identity != nil {
			headers["X-Aicat-Peer-Identity"] = identity.Authority + "/" + identity.Subject
		}
	}
	return headers
}

func (d *Dispatcher) Close() {
	<-d.done
	if d.ownsRunner {
		d.runner.Close()
	}
	d.wg.Wait()
}

type DispatcherOptions struct {
	SelfID    string
	Source    string
	Connected func() bool
	Changed   func()
	Runner    *agent.Runner
}

func (s *Inbox) Dispatcher(ctx context.Context, options DispatcherOptions) *Dispatcher {
	return dispatcherForRooms(ctx, s.rooms, options)
}
func dispatcherForRooms(ctx context.Context, rooms *roomStore, options DispatcherOptions) *Dispatcher {
	rooms.tasks.reset()
	runner := options.Runner
	ownsRunner := runner == nil
	if runner == nil {
		runner = agent.New()
	}
	return &Dispatcher{ctx: ctx, rooms: rooms, id: rooms.channel, runner: runner, ownsRunner: ownsRunner, source: options.Source, notify: options.Changed, isConnected: options.Connected, options: options, active: map[string]chan struct{}{}, done: make(chan struct{}), wake: make(chan struct{}, 1)}
}
func (s *Inbox) Tasks(source string) []Task { return s.rooms.tasks.list(source) }
