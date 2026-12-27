package outbox

// Event is a typed result published by the outbox worker.
type Event interface {
	isOutboxEvent()
}

// Snapshot describes the current offline-operation queue.
type Snapshot struct {
	Pending int
	Failed  int
	Reason  string
}

// QueueStateEvent reports replay progress and the latest queue counts.
type QueueStateEvent struct {
	Snapshot  Snapshot
	Done      int
	Transient error
}

func (QueueStateEvent) isOutboxEvent() {}
