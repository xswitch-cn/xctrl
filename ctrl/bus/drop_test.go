package bus

import "testing"

func TestBusDrops(t *testing.T) {
	b := newBus()
	b.ch = make(chan *Subscriber, 4)
	q := &queue{inbound: make(chan *Event, 1)}
	b.queues["call"] = q
	group := newSubscriberGroup("call")
	group.Add(newSubscriber("call", "call", nil))
	group.Add(newSubscriber("call", "missing", nil))
	b.subscribers["call"] = group

	b.publish(NewEvent("START", "call", nil, nil))
	b.publish(NewEvent("ANSWER", "call", nil, nil))
	b.publish(NewEvent("DESTROY", "other", nil, nil))
	b.publish(NewEvent("DESTROY", "other", nil, nil))
	b.publish(NewEvent("HANGUP", "call", nil, nil))
	close(b.ch)
	b.mainLoop()

	if b.busFull.total != 1 || b.queueFull.total != 1 || b.noSubscriber.total != 2 || b.noQueue.total != 2 {
		t.Fatalf("unexpected drops: bus_full=%d queue_full=%d no_subscriber=%d no_queue=%d",
			b.busFull.total, b.queueFull.total, b.noSubscriber.total, b.noQueue.total)
	}
	if len(q.inbound) != 1 || (<-q.inbound).Flag != "START" {
		t.Fatal("expected the first event to stay queued")
	}
}
