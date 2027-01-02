package notify

import (
	"sync"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// maxStreams is how many live connections one person may hold; opening
// another closes the oldest.
const maxStreams = 8

// Client is one open browser tab.
type Client struct {
	group string
	// Events carries new notifications.
	Events chan Notification
	// Wake signals that Changed has topics to read.
	Wake chan struct{}
	// Done closes when the server wants the connection to end.
	Done chan struct{}

	mu      sync.Mutex
	changed map[string]bool
	once    sync.Once
}

func (c *Client) close() { c.once.Do(func() { close(c.Done) }) }

// Changed returns the topics that changed since the last call. Many changes
// in a burst come out as one.
func (c *Client) Changed() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.changed))
	for topic := range c.changed {
		out = append(out, topic)
	}
	clear(c.changed)
	return out
}

func (c *Client) mark(topic string) {
	c.mu.Lock()
	c.changed[topic] = true
	c.mu.Unlock()
	select {
	case c.Wake <- struct{}{}:
	default:
	}
}

// Hub holds this process's open streams. Other instances hold their own and
// learn of the same changes from their own change stream.
type Hub struct {
	mu      sync.Mutex
	clients map[string][]*Client // by person, oldest first
	closed  bool
}

func newHub() *Hub { return &Hub{clients: map[string][]*Client{}} }

const staffGroup = "staff:"

// Subscribe opens a stream for a customer, or for a staff member.
func (h *Hub) Subscribe(user bson.ObjectID, staff bool) *Client {
	group := user.Hex()
	if staff {
		group = staffGroup + group
	}
	c := &Client{group: group, Events: make(chan Notification, 16), Wake: make(chan struct{}, 1), Done: make(chan struct{}), changed: map[string]bool{}}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		c.close()
		return c
	}
	list := h.clients[group]
	if len(list) >= maxStreams {
		list[0].close()
		list = list[1:]
	}
	h.clients[group] = append(list[:len(list):len(list)], c)
	return c
}

func (h *Hub) Unsubscribe(c *Client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	kept := []*Client{}
	for _, other := range h.clients[c.group] {
		if other != c {
			kept = append(kept, other)
		}
	}
	if len(kept) == 0 {
		delete(h.clients, c.group)
	} else {
		h.clients[c.group] = kept
	}
	c.close()
}

// each calls fn for every stream of a customer or, for the zero id, of staff.
func (h *Hub) each(user bson.ObjectID, fn func(*Client)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !user.IsZero() {
		for _, c := range h.clients[user.Hex()] {
			fn(c)
		}
		return
	}
	for group, list := range h.clients {
		if len(group) > len(staffGroup) && group[:len(staffGroup)] == staffGroup {
			for _, c := range list {
				fn(c)
			}
		}
	}
}

func (h *Hub) publish(n Notification) {
	h.each(n.User, func(c *Client) {
		select {
		case c.Events <- n:
		default:
			c.close() // Too slow to keep up: it reconnects and reads the list.
		}
	})
}

func (h *Hub) changed(user bson.ObjectID, topic string) {
	h.each(user, func(c *Client) { c.mark(topic) })
}

func (h *Hub) shutdown() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for _, list := range h.clients {
		for _, c := range list {
			c.close()
		}
	}
}
