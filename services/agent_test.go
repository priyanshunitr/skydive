package services

import "testing"

func TestOnlyOneStartSucceeds(t *testing.T) {
	service := &AgentServices{}
	const callers = 32
	ready := make(chan struct{})
	results := make(chan bool, callers)

	for range callers {
		go func() {
			<-ready
			_, started := service.StartAgentService("concurrent")
			results <- started
		}()
	}
	close(ready)

	starts := 0
	for range callers {
		if <-results {
			starts++
		}
	}
	if starts != 1 {
		t.Fatalf("got %d successful starts, want 1", starts)
	}
}
