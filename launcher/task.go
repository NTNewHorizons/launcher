package main

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"
)

// Task is the one long job the launcher runs at a time.
type Task struct {
	mu     sync.Mutex
	Kind   string
	Title  string
	stage  string
	done   atomic.Int64
	total  atomic.Int64
	unit   string
	err    string
	fin    bool
	result any
	cancel context.CancelFunc
	noStop bool
	lastN  int64
	lastT  time.Time
	speed  float64
	id     int64
}

type TaskView struct {
	ID     int64   `json:"id"`
	Kind   string  `json:"kind"`
	Title  string  `json:"title"`
	Stage  string  `json:"stage"`
	Done   int64   `json:"done"`
	Total  int64   `json:"total"`
	Unit   string  `json:"unit"`
	Speed  float64 `json:"speed"`
	Err    string  `json:"err,omitempty"`
	Fin    bool    `json:"finished"`
	CanTop bool    `json:"canStop"`
	Result any     `json:"result,omitempty"`
}

func (t *Task) Stage(s, unit string, total int64) {
	t.mu.Lock()
	t.stage, t.unit = s, unit
	t.speed, t.lastN, t.lastT = 0, 0, time.Now()
	t.mu.Unlock()
	t.done.Store(0)
	t.total.Store(total)
}
func (t *Task) Add(n int64) { t.done.Add(n) }

func (t *Task) view() *TaskView {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := t.done.Load()
	if dt := time.Since(t.lastT).Seconds(); dt >= 0.7 {
		s := float64(n-t.lastN) / dt
		if t.speed == 0 {
			t.speed = s
		} else {
			t.speed = t.speed*0.7 + s*0.3
		}
		t.lastN, t.lastT = n, time.Now()
	}
	return &TaskView{t.id, t.Kind, t.Title, t.stage, n, t.total.Load(), t.unit, max(0, t.speed), t.err, t.fin, !t.noStop && !t.fin, t.result}
}

var taskID atomic.Int64

func (a *App) start(kind, title string, f func(ctx context.Context, t *Task) (any, error)) error {
	a.tmu.Lock()
	defer a.tmu.Unlock()
	if a.task != nil && !a.task.finished() {
		return errors.New("Something else is still in progress. Let it finish first.")
	}
	ctx, cancel := context.WithCancel(context.Background())
	t := &Task{Kind: kind, Title: title, cancel: cancel, lastT: time.Now(), id: taskID.Add(1)}
	a.task = t
	go func() {
		defer cancel()
		var res any
		var err error
		func() {
			defer func() {
				if r := recover(); r != nil {
					logf("panic in %s: %v\n%s", kind, r, debug.Stack())
					err = fmt.Errorf("The launcher hit a bug: %v", r)
				}
			}()
			res, err = f(ctx, t)
		}()
		t.mu.Lock()
		defer t.mu.Unlock()
		t.fin, t.result = true, res
		if err != nil {
			logf("%s failed: %v", kind, err)
			t.err = sentence(err.Error())
			if errors.Is(err, context.Canceled) && ctx.Err() != nil {
				t.err = "Stopped."
			}
		}
	}()
	return nil
}

func (t *Task) finished() bool { t.mu.Lock(); defer t.mu.Unlock(); return t.fin }

func (a *App) busy() bool {
	a.tmu.Lock()
	defer a.tmu.Unlock()
	return a.task != nil && !a.task.finished()
}

func sentence(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	if r[0] >= 'a' && r[0] <= 'z' {
		r[0] -= 32
	}
	if c := r[len(r)-1]; c != '.' && c != '!' && c != '?' {
		r = append(r, '.')
	}
	return string(r)
}
