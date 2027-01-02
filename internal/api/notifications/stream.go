package notifications

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/emmac-bebox/emmac-bebox-api/internal/api/auth"
	"github.com/gin-gonic/gin"
)

const (
	// Comments sent this often keep proxies from closing a quiet stream.
	heartbeat = 20 * time.Second
	// A stream ends after this long and the browser opens another, so a
	// revoked session or a role change takes effect.
	streamLife = 10 * time.Minute
)

// stream sends notifications as they happen, as server-sent events:
//
//	ready         the stream is open; read the list for anything missed
//	notification  a new notification, as the list returns it
//	changed       {"topics": [...]}: orders, inventory or notifications
//	              changed, so refresh what is on screen
func (a *Handler) stream(c *gin.Context, staff bool) {
	client := a.engine.Hub().Subscribe(auth.CurrentUser(c).ID, staff)
	defer a.engine.Hub().Unsubscribe(client)
	// The server's request timeouts are for ordinary requests.
	control := http.NewResponseController(c.Writer)
	_ = control.SetReadDeadline(time.Time{})
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-store, no-transform")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	write := func(text string) bool {
		_ = control.SetWriteDeadline(time.Now().Add(heartbeat))
		if _, err := c.Writer.WriteString(text); err != nil {
			return false
		}
		return control.Flush() == nil
	}
	event := func(name string, data any) bool {
		body, err := json.Marshal(data)
		return err == nil && write(fmt.Sprintf("event: %s\ndata: %s\n\n", name, body))
	}
	if !write("retry: 3000\n\n") || !event("ready", gin.H{}) {
		return
	}
	beat := time.NewTicker(heartbeat)
	defer beat.Stop()
	end := time.NewTimer(streamLife)
	defer end.Stop()
	for ok := true; ok; {
		select {
		case <-c.Request.Context().Done():
			return
		case <-client.Done:
			return
		case <-end.C:
			return
		case <-beat.C:
			ok = write(": keep-alive\n\n")
		case n := <-client.Events:
			ok = event("notification", n)
		case <-client.Wake:
			if topics := client.Changed(); len(topics) > 0 {
				ok = event("changed", gin.H{"topics": topics})
			}
		}
	}
}
