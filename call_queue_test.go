package whatsmeow

import (
	"context"
	"testing"
	"time"

	waBinary "go.mau.fi/whatsmeow/binary"
	waLog "go.mau.fi/whatsmeow/util/log"
)

func TestCallQueueDoesNotWaitForMessageProcessing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	blocked, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	received := make(chan string, 3)
	cli := &Client{Log: waLog.Noop, recvLog: waLog.Noop}
	cli.nodeHandlers = map[string]nodeHandler{
		"message": func(context.Context, *waBinary.Node) { close(blocked); <-release },
		"call":    func(_ context.Context, node *waBinary.Node) { received <- node.Attrs["id"].(string) },
	}
	messages := make(chan *waBinary.Node, 4)
	calls := make(chan *waBinary.Node, 4)
	messageWait, callWait := make(chan struct{}), make(chan struct{})
	go cli.handlerQueueLoop(ctx, ctx, messages, messageWait)
	go cli.callEventQueueLoop(ctx, ctx, calls, callWait)
	defer func() {
		cancel()
		for _, done := range []chan struct{}{callWait, messageWait} {
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Error("connection queue did not stop")
			}
		}
	}()
	send := func(node waBinary.Node) {
		data, err := waBinary.Marshal(node)
		if err != nil {
			t.Fatal(err)
		}
		cli.handleFrame(ctx, data, messages, calls)
	}
	send(waBinary.Node{Tag: "message"})
	select {
	case <-blocked:
	case <-time.After(time.Second):
		t.Fatal("message handler did not start")
	}
	for _, id := range []string{"offer", "accept", "terminate"} {
		send(waBinary.Node{Tag: "call", Attrs: waBinary.Attrs{"id": id}})
	}
	for _, expected := range []string{"offer", "accept", "terminate"} {
		select {
		case got := <-received:
			if got != expected {
				t.Fatalf("call order changed: got %s want %s", got, expected)
			}
		case <-time.After(time.Second):
			t.Fatal("call was blocked by message processing")
		}
	}
}

func TestFullCallQueueCancelsWithoutStartingBackgroundSend(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	queue := make(chan *waBinary.Node, 1)
	first := &waBinary.Node{Tag: "call"}
	queue <- first
	cli := &Client{Log: waLog.Noop}
	done := make(chan struct{})
	go func() {
		cli.enqueueCallEvent(ctx, &waBinary.Node{Tag: "call"}, queue)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("full call queue did not stop on disconnect")
	}
	if len(queue) != 1 || <-queue != first {
		t.Fatal("pending call was reordered or replaced")
	}
}

func TestCallQueueStopsDuringCallHandler(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer func() {
		close(release)
		select {
		case <-finished:
		case <-time.After(time.Second):
			t.Error("call callback did not finish")
		}
	}()
	cli := &Client{Log: waLog.Noop, nodeHandlers: map[string]nodeHandler{
		"call": func(context.Context, *waBinary.Node) {
			close(started)
			<-release
			close(finished)
		},
	}}
	queue := make(chan *waBinary.Node, 1)
	queue <- &waBinary.Node{Tag: "call"}
	done := make(chan struct{})
	go cli.callEventQueueLoop(ctx, ctx, queue, done)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("call handler did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("disconnect waited for call callback")
	}
}
