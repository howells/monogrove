package tui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/howells/monogrove/internal/desktop"
)

// pulseTickMsg is sent every 600ms while a non-Ready phase is active. It
// flips the status dot between filled and hollow.
type pulseTickMsg struct{}

const pulseInterval = 600 * time.Millisecond

func pulseTick() tea.Cmd {
	return tea.Tick(pulseInterval, func(time.Time) tea.Msg { return pulseTickMsg{} })
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(func() tea.Msg { return startLoadMsg{} }, pulseTick())
}

// startLoadMsg starts the first scan. Init can't, because it can't change the
// model.
type startLoadMsg struct{}

// startLoad scans the projects folder and looks up every package.
func (m *Model) startLoad(status string) tea.Cmd {
	m.phase = Scanning
	m.statusMsg = status
	progress := make(chan loadProgressMsg)
	m.loadProgress = progress
	ctx, service := m.ctx, m.service
	load := func() tea.Msg {
		defer close(progress)
		result, err := service.LoadPackages(ctx, nil, func(p desktop.LoadProgress) {
			send(ctx, progress, loadProgressMsg(p))
		})
		return loadDoneMsg{result: result, err: err}
	}
	return tea.Batch(load, receive(progress))
}

// send delivers a progress message, unless ctx ends first. Nothing receives
// after the program has quit.
func send[T any](ctx context.Context, ch chan<- T, msg T) {
	select {
	case ch <- msg:
	case <-ctx.Done():
	}
}

// receive waits for the next progress message.
func receive[T any](ch <-chan T) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-ch
		if !ok {
			return nil
		}
		return msg
	}
}
