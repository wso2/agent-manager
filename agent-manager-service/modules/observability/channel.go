// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs LLC licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package observability

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

const (
	// channelPoll is how often an amp-api copy reads the messages of the planes connected to it.
	channelPoll = time.Second
	// pingEvery and pongWait are the channel's ping interval and how long a plane may stay silent.
	pingEvery = 20 * time.Second
	pongWait  = 2*pingEvery + 5*time.Second
	// seenFor is how long after seen_at a plane counts as connected.
	seenFor = 2*pingEvery + 5*time.Second
	// deliverBatch is the most messages one read of the table sends.
	deliverBatch = 200
)

// planeState is a plane's row: its newest message's number and when it was last seen connected.
type planeState struct {
	PlaneID   string     `gorm:"column:plane_id;primaryKey"`
	Seq       int64      `gorm:"column:seq"`
	SeenAt    *time.Time `gorm:"column:seen_at"`
	UpdatedAt time.Time  `gorm:"column:updated_at"`
}

func (planeState) TableName() string { return "mod_observability_plane_states" }

// planeMessage is a message that waits for its plane to confirm it.
type planeMessage struct {
	ID        string     `gorm:"column:id;primaryKey"`
	PlaneID   string     `gorm:"column:plane_id"`
	Seq       int64      `gorm:"column:seq"`
	Kind      string     `gorm:"column:kind"`
	Body      string     `gorm:"column:body"`
	ExpiresAt *time.Time `gorm:"column:expires_at"`
	CreatedAt time.Time  `gorm:"column:created_at"`
}

func (planeMessage) TableName() string { return "mod_observability_plane_messages" }

// outbound is a message to queue for a plane; a second one with the same ID is dropped.
type outbound struct {
	ID   string
	Kind string
	Body any
	// Expires, when set, is when the message is dropped unsent.
	Expires time.Time
}

// inbound handles a message a plane sent; one with an ID is confirmed when it returns nil.
type inbound func(ctx context.Context, from *planeConn, msg obsproto.Message) error

// copySource reads one part of the full copy a plane gets when it connects.
type copySource func(ctx context.Context, plane string) (any, error)

// planeConns are a plane's connections to this amp-api copy, oldest first, and its own sender.
type planeConns struct {
	conns []*planeConn
	// sent is the number of the last message sent since the connections last changed.
	sent int64
	// changes counts the changes to conns.
	changes int
	// next hands the plane's sender the plane's newest message number; done ends the sender.
	next chan planeState
	done chan struct{}
}

// hub is amp-api's end of the channel: it keeps each plane's connections, queues messages in the table and sends them,
// one sender per plane.
type hub struct {
	db      func() *gorm.DB
	log     *slog.Logger
	checkIn func(context.Context, modkit.CheckIn) (modkit.Workload, error)
	// shared is whether there is a shared plane; moved, when set, tells of an organization moved to another plane in tx.
	shared    bool
	moved     func(ctx context.Context, tx *gorm.DB, org string) error
	poll      time.Duration
	pingEvery time.Duration
	pongWait  time.Duration

	// copies and handlers are set before the hub serves.
	copies   map[string]copySource
	handlers map[string]inbound

	mu     sync.Mutex
	planes map[string]*planeConns
	tries  map[string][]time.Time
	// opening counts each plane's connections being opened on this copy.
	opening map[string]int
	// marked is when this copy last recorded each plane as connected.
	marked map[string]time.Time
	wake   chan struct{}
}

// newHub is a hub with no connection, for an install with a shared plane; its full copy says which organizations a plane serves.
func newHub(db func() *gorm.DB, log *slog.Logger, checkIn func(context.Context, modkit.CheckIn) (modkit.Workload, error)) *hub {
	h := &hub{
		db: db, log: log, checkIn: checkIn, shared: true, poll: channelPoll, pingEvery: pingEvery, pongWait: pongWait,
		copies: map[string]copySource{}, handlers: map[string]inbound{},
		planes: map[string]*planeConns{}, tries: map[string][]time.Time{}, opening: map[string]int{}, marked: map[string]time.Time{},
		wake: make(chan struct{}, 1),
	}
	h.addCopy(obsproto.PartOrgs, h.orgsCopy)
	return h
}

// on sets the handler of a kind of message planes send.
func (h *hub) on(kind string, handle inbound) { h.handlers[kind] = handle }

// addCopy adds a part to the full copy.
func (h *hub) addCopy(part string, source copySource) { h.copies[part] = source }

// queue is queueTx in a transaction of its own; the message is sent at once when its plane is connected here.
func (h *hub) queue(ctx context.Context, plane string, out outbound) error {
	err := h.db().WithContext(ctx).Transaction(func(tx *gorm.DB) error { return h.queueTx(ctx, tx, plane, out) })
	if err == nil {
		h.nudge()
	}
	return err
}

// lockPlane takes plane's row lock in tx by moving its message number on, adding the row if it has none.
func lockPlane(ctx context.Context, tx *gorm.DB, plane string) error {
	tx = tx.WithContext(ctx)
	now := dbx.Now()
	number := func() (int64, error) {
		r := tx.Model(&planeState{}).Where("plane_id = ?", plane).
			Updates(map[string]any{"seq": gorm.Expr("seq + 1"), "updated_at": now})
		return r.RowsAffected, r.Error
	}
	numbered, err := number()
	if err == nil && numbered == 0 {
		// The plane has no row yet: add it, which another copy may do at the same time, and number again.
		if _, err = dbx.InsertIfAbsent(tx, &planeState{PlaneID: plane, UpdatedAt: now}); err == nil {
			_, err = number()
		}
	}
	return err
}

// queueTx writes a message for plane in tx, numbered under the plane's row lock so messages keep commit order.
func (h *hub) queueTx(ctx context.Context, tx *gorm.DB, plane string, out outbound) error {
	body, err := json.Marshal(out.Body)
	if err != nil {
		return fmt.Errorf("encoding a %s message: %w", out.Kind, err)
	}
	if err := lockPlane(ctx, tx, plane); err != nil {
		return fmt.Errorf("numbering a %s message: %w", out.Kind, err)
	}
	tx = tx.WithContext(ctx)
	now := dbx.Now()
	var state planeState
	if err := tx.Select("seq").Where("plane_id = ?", plane).Take(&state).Error; err != nil {
		return fmt.Errorf("numbering a %s message: %w", out.Kind, err)
	}
	row := planeMessage{ID: out.ID, PlaneID: plane, Seq: state.Seq, Kind: out.Kind, Body: string(body), CreatedAt: now}
	if !out.Expires.IsZero() {
		expires := out.Expires.UTC()
		row.ExpiresAt = &expires
	}
	if _, err := dbx.InsertIfAbsent(tx, &row); err != nil {
		return fmt.Errorf("writing a %s message: %w", out.Kind, err)
	}
	return nil
}

// drop removes a message, sent or not.
func (h *hub) drop(ctx context.Context, id string) error {
	return h.db().WithContext(ctx).Where("id = ?", id).Delete(&planeMessage{}).Error
}

// confirmed removes a message its plane confirmed.
func (h *hub) confirmed(ctx context.Context, plane, id string) {
	if !isUUID(id) {
		return
	}
	if err := h.db().WithContext(ctx).Where("id = ? AND plane_id = ?", id, plane).Delete(&planeMessage{}).Error; err != nil {
		h.log.WarnContext(ctx, "observability: removing a confirmed message failed; it is sent again", "plane", plane, "message", id, "error", err)
	}
}

// nudge asks run to read the table now.
func (h *hub) nudge() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// run sends waiting messages to the planes connected to this copy until ctx ends, then closes their connections.
func (h *hub) run(ctx context.Context) error {
	t := time.NewTicker(h.poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			h.closeAll()
			return nil
		case <-t.C:
		case <-h.wake:
		}
		h.deliver(ctx)
	}
}

// deliver hands each connected plane's sender the plane's newest message number, starting the sender if it has none.
func (h *hub) deliver(ctx context.Context) {
	h.mu.Lock()
	ids := make([]string, 0, len(h.planes))
	for id := range h.planes {
		ids = append(ids, id)
	}
	h.mu.Unlock()
	if len(ids) == 0 {
		return
	}
	var states []planeState
	if err := h.db().WithContext(ctx).Where("plane_id IN ?", ids).Find(&states).Error; err != nil {
		if ctx.Err() == nil {
			h.log.WarnContext(ctx, "observability: reading the planes' message numbers failed", "error", err)
		}
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, state := range states {
		p := h.planes[state.PlaneID]
		if p == nil || state.Seq <= p.sent {
			continue
		}
		if p.next == nil {
			p.next, p.done = make(chan planeState, 1), make(chan struct{})
			go h.sender(ctx, p)
		}
		select {
		case p.next <- state:
		default:
			// The sender has a number to work on; it reads every message after the last it sent.
		}
	}
}

// sender sends one plane its messages, so a plane that stops reading holds up only itself.
func (h *hub) sender(ctx context.Context, p *planeConns) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.done:
			return
		case state := <-p.next:
			h.deliverTo(ctx, p, state)
		}
	}
}

// deliverTo sends a plane's newest connection its messages after the last sent, dropping those that expired; a list of
// organizations goes to every connection, since each copy of the plane keeps its own.
func (h *hub) deliverTo(ctx context.Context, p *planeConns, state planeState) {
	h.mu.Lock()
	if len(p.conns) == 0 || state.Seq <= p.sent {
		h.mu.Unlock()
		return
	}
	others, c, sent, changes := slices.Clone(p.conns[:len(p.conns)-1]), p.conns[len(p.conns)-1], p.sent, p.changes
	h.mu.Unlock()

	db := h.db().WithContext(ctx)
	var rows []planeMessage
	if err := db.Where("plane_id = ? AND seq > ?", state.PlaneID, sent).Order("seq").Limit(deliverBatch).Find(&rows).Error; err != nil {
		if ctx.Err() == nil {
			h.log.WarnContext(ctx, "observability: reading a plane's messages failed", "plane", state.PlaneID, "error", err)
		}
		return
	}
	now := dbx.Now()
	for _, row := range rows {
		if row.ExpiresAt != nil && !row.ExpiresAt.After(now) {
			if err := db.Where("id = ?", row.ID).Delete(&planeMessage{}).Error; err != nil {
				h.log.WarnContext(ctx, "observability: dropping an expired message failed", "message", row.ID, "error", err)
			}
		} else {
			msg := obsproto.Message{ID: row.ID, Kind: row.Kind, Seq: row.Seq, Body: json.RawMessage(row.Body)}
			if err := c.send(msg); err != nil {
				h.log.WarnContext(ctx, "observability: sending to a plane failed; closing its connection", "plane", c.plane, "instance", c.instance, "error", err)
				c.close(closeGoingAway, "send failed")
				return
			}
			if row.Kind == obsproto.KindPlaneOrgs {
				for _, o := range others {
					if err := o.send(msg); err != nil {
						h.log.WarnContext(ctx, "observability: sending a plane its organizations failed; closing that connection", "plane", o.plane, "instance", o.instance, "error", err)
						o.close(closeGoingAway, "send failed")
					}
				}
			}
		}
		sent = row.Seq
	}
	more := len(rows) == deliverBatch
	if !more {
		sent = max(sent, state.Seq)
	}
	h.mu.Lock()
	if p.changes == changes {
		p.sent = sent
	}
	h.mu.Unlock()
	if more {
		h.nudge()
	}
}

// register adds a connection, closing an older one of the same instance, and has everything unconfirmed sent again.
func (h *hub) register(c *planeConn) {
	h.mu.Lock()
	p := h.planes[c.plane]
	if p == nil {
		p = &planeConns{}
		h.planes[c.plane] = p
	}
	var old []*planeConn
	kept := p.conns[:0]
	for _, o := range p.conns {
		if o.instance == c.instance {
			old = append(old, o)
		} else {
			kept = append(kept, o)
		}
	}
	p.conns, p.sent = append(kept, c), 0
	p.changes++
	h.mu.Unlock()
	for _, o := range old {
		o.close(closeNormal, "superseded by a new connection")
	}
	h.nudge()
}

// unregister removes a connection and closes it; it reports whether the plane has none left on this copy.
func (h *hub) unregister(c *planeConn) (last bool) {
	h.mu.Lock()
	if p := h.planes[c.plane]; p != nil {
		kept := p.conns[:0]
		for _, o := range p.conns {
			if o != c {
				kept = append(kept, o)
			}
		}
		if len(kept) != len(p.conns) {
			p.conns, p.sent = kept, 0
			p.changes++
			last = len(kept) == 0
		}
		if len(p.conns) == 0 {
			delete(h.planes, c.plane)
			if p.done != nil {
				close(p.done)
			}
		}
	}
	h.mu.Unlock()
	c.close(closeNormal, "closed")
	h.nudge()
	return last
}

// closeAll closes every connection.
func (h *hub) closeAll() {
	h.mu.Lock()
	var all []*planeConn
	for _, p := range h.planes {
		all = append(all, p.conns...)
	}
	h.mu.Unlock()
	for _, c := range all {
		c.close(closeGoingAway, "amp-api is stopping")
	}
}

// closePlane closes a plane's connections to this copy.
func (h *hub) closePlane(planeID, why string) {
	h.mu.Lock()
	var conns []*planeConn
	if p := h.planes[planeID]; p != nil {
		conns = append(conns, p.conns...)
	}
	h.mu.Unlock()
	for _, c := range conns {
		c.close(closeRefused, why)
	}
}

// fullCopy is the first message a plane gets on a connection: every part, read after the plane's message number.
func (h *hub) fullCopy(ctx context.Context, plane string) (obsproto.Message, error) {
	db := h.db().WithContext(ctx)
	var state planeState
	if err := db.Select("seq").Where("plane_id = ?", plane).Limit(1).Find(&state).Error; err != nil {
		return obsproto.Message{}, fmt.Errorf("reading the plane's message number: %w", err)
	}
	full := obsproto.Copy{Plane: plane, Seq: state.Seq, Parts: map[string]json.RawMessage{}}
	for part, source := range h.copies {
		v, err := source(ctx, plane)
		if err != nil {
			return obsproto.Message{}, fmt.Errorf("reading the copy's %s: %w", part, err)
		}
		raw, err := json.Marshal(v)
		if err != nil {
			return obsproto.Message{}, fmt.Errorf("encoding the copy's %s: %w", part, err)
		}
		full.Parts[part] = raw
	}
	body, err := json.Marshal(full)
	if err != nil {
		return obsproto.Message{}, err
	}
	return obsproto.Message{Kind: obsproto.KindCopy, Body: body}, nil
}

// seen records that plane is connected now, or, with connected false, that its last connection here closed; that clears
// seen_at only if no other copy recorded the plane as connected since this one did.
func (h *hub) seen(ctx context.Context, plane string, connected bool) {
	h.mark(ctx, plane, connected, true)
}

// mark is seen; with add false a plane with no row, one disconnected meanwhile, gets none.
func (h *hub) mark(ctx context.Context, plane string, connected, add bool) {
	db := h.db().WithContext(ctx)
	now := dbx.Now()
	var at *time.Time
	h.mu.Lock()
	last, markedHere := h.marked[plane]
	if connected {
		at = &now
		h.marked[plane] = now
	} else {
		delete(h.marked, plane)
	}
	h.mu.Unlock()
	if !connected && !markedHere {
		return
	}
	mark := func() (int64, error) {
		q := db.Model(&planeState{}).Where("plane_id = ?", plane)
		if !connected {
			q = q.Where("seen_at <= ?", last)
		}
		r := q.Update("seen_at", at)
		return r.RowsAffected, r.Error
	}
	marked, err := mark()
	if err == nil && marked == 0 && connected && add {
		// The plane has no row yet: add it, which another copy may do at the same time, and mark it again if so.
		var added bool
		if added, err = dbx.InsertIfAbsent(db, &planeState{PlaneID: plane, SeenAt: at, UpdatedAt: now}); err == nil && !added {
			_, err = mark()
		}
	}
	if err != nil && ctx.Err() == nil {
		h.log.WarnContext(ctx, "observability: recording a plane's connection failed", "plane", plane, "error", err)
	}
}

// seenConnected reports whether plane was seen connected to any amp-api copy within seenFor of now.
func seenConnected(ctx context.Context, db *gorm.DB, plane string, now time.Time) (bool, error) {
	var state planeState
	if err := db.WithContext(ctx).Where("plane_id = ?", plane).Limit(1).Find(&state).Error; err != nil {
		return false, err
	}
	return state.SeenAt != nil && now.Sub(*state.SeenAt) <= seenFor, nil
}

// Health's line for the channel.
const (
	channelLine         = "channel"
	channelConnected    = "connected"
	channelNotConnected = "not connected"
)

// channelHealth says whether the shared plane is connected to any amp-api copy, and how many messages wait if not.
func channelHealth(ctx context.Context, db *gorm.DB, now time.Time) string {
	db = db.WithContext(ctx)
	connected, err := seenConnected(ctx, db, obsproto.SharedPlane, now)
	if err != nil {
		return "unknown: reading the plane's row failed"
	}
	if connected {
		return channelConnected
	}
	var waiting int64
	live := db.Model(&planeMessage{}).Where("plane_id = ? AND (expires_at IS NULL OR expires_at > ?)", obsproto.SharedPlane, now.UTC())
	if err := live.Count(&waiting).Error; err != nil || waiting == 0 {
		return channelNotConnected
	}
	if waiting == 1 {
		return channelNotConnected + ": 1 message waits for observability-query"
	}
	return fmt.Sprintf("%s: %d messages wait for observability-query", channelNotConnected, waiting)
}
