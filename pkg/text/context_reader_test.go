package text

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

func TestContextReaderReturnsOnCancel(t *testing.T) {
	t.Parallel()

	pr, pw := io.Pipe()
	defer pw.Close()

	ctx, cancel := context.WithCancel(context.Background())
	l := NewLogger(io.Discard, io.Discard, NewContextReader(ctx, pr), false, "test")

	errCh := make(chan error, 1)
	go func() {
		_, err := l.GetInput("", false)
		errCh <- err
	}()

	cancel()

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("GetInput kept waiting after the context was canceled")
	}
}

func TestContextReaderPassesInput(t *testing.T) {
	t.Parallel()

	pr, pw := io.Pipe()

	l := NewLogger(io.Discard, io.Discard, NewContextReader(context.Background(), pr), false, "test")

	go func() {
		_, _ = pw.Write([]byte("1 2 3\n"))
		pw.Close()
	}()

	got, err := l.GetInput("", false)
	if err != nil {
		t.Fatal(err)
	}

	if got != "1 2 3" {
		t.Fatalf("expected %q, got %q", "1 2 3", got)
	}
}

func TestContinueTaskCanceledIsNo(t *testing.T) {
	t.Parallel()

	for _, preset := range []bool{true, false} {
		pr, pw := io.Pipe()
		defer pw.Close()

		ctx, cancel := context.WithCancel(context.Background())
		l := NewLogger(io.Discard, io.Discard, NewContextReader(ctx, pr), false, "test")

		cancel()

		if l.ContinueTask("remove everything?", preset, false) {
			t.Fatalf("canceled prompt with preset %v was taken as yes", preset)
		}
	}
}
