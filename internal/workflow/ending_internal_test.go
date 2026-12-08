package workflow

import "context"

func (m *memory) GetRunEnding(_ context.Context, id string) (*RunEnding, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ending, found := m.endings[id]
	if !found {
		return nil, nil
	}
	return &ending, nil
}

func (m *memory) RequestRunEnd(_ context.Context, id string, entry int, ending RunEnding) (RunEnding, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, run := range m.runs {
		if run.ID != id {
			continue
		}
		if run.Status.State.IsTerminal() {
			return RunEnding{}, ErrRunEnded
		}
		if previous, found := m.endings[id]; found {
			return previous, nil
		}
		if entry >= 0 && entry != run.Status.StepEntry {
			return RunEnding{}, ErrRunMoved
		}
		m.endings[id] = ending
		return ending, nil
	}
	return RunEnding{}, ErrNoRun
}
