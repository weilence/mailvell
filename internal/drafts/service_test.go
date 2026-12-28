package drafts

import (
	"context"
	"testing"

	"github.com/weilence/mailvell/internal/mailcache"
)

func TestServicePreservesSaveDeleteOrder(t *testing.T) {
	order := make(chan string, 4)
	release := make(chan struct{})
	service := NewService(Backend{
		Save: func(ctx context.Context, d mailcache.Draft) (mailcache.Draft, error) {
			order <- "save-start"
			<-release
			order <- "save-end"
			return d, nil
		},
		Delete: func(ctx context.Context, id string) error {
			order <- "delete"
			return nil
		},
	}, nil)
	defer service.Stop(nil)
	if !service.save(mailcache.Draft{ID: "one"}, nil) {
		t.Fatal("save was rejected before stop")
	}
	if !service.delete("one", nil) {
		t.Fatal("delete was rejected before stop")
	}
	if got := receive(t, order, "save start"); got != "save-start" {
		t.Fatalf("first operation = %q", got)
	}
	select {
	case got := <-order:
		t.Fatalf("operation %q ran before the in-flight save finished", got)
	default:
	}
	close(release)
	if got := receive(t, order, "save end"); got != "save-end" {
		t.Fatalf("second operation = %q", got)
	}
	if got := receive(t, order, "queued delete"); got != "delete" {
		t.Fatalf("third operation = %q", got)
	}
}
