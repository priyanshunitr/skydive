package services

import "sync"

type AgentServices struct {
	mu     sync.RWMutex
	status AgentStatus
}

type AgentStatus struct {
	Running bool   `json:"running"`
	Mode    string `json:"mode"`
}

func (a *AgentServices) GetAgentStatusService() AgentStatus {
	a.mu.RLock()
	defer a.mu.RUnlock()

	return a.status
}

// StartAgentService returns the current status and whether this call started the session.
func (a *AgentServices) StartAgentService(mode string) (AgentStatus, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.status.Running {
		return a.status, false
	}

	a.status = AgentStatus{
		Running: true,
		Mode:    mode,
	}
	return a.status, true
}

func (a *AgentServices) StopAgentService() AgentStatus {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.status = AgentStatus{}
	return a.status
}
