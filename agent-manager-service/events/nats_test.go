// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

package events

import (
	"context"
	"crypto/tls"
	"encoding/pem"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNATSSetupPreservesEventsBeforeWorkersStart(t *testing.T) {
	const name = "test-fanout"
	prev := provisionedConsumers
	provisionedConsumers = []string{name}
	t.Cleanup(func() { provisionedConsumers = prev })
	bus, err := StartEmbedded(slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(bus.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	require.NoError(t, bus.Setup(ctx))

	first := New("first", TypeMonitorRunSucceeded, ScopeAgent, "org", "project", "agent", time.Now())
	require.NoError(t, bus.PublishEvent(ctx, first, []byte("first")))
	// Another replica's setup must not move the durable's start point
	// past events published while workers were starting.
	require.NoError(t, bus.Setup(ctx))
	received := make(chan Message, 4)
	sub, err := bus.SubscribeEvents(ctx, name, func(msg Message) { received <- msg })
	require.NoError(t, err)
	t.Cleanup(sub.Stop)
	select {
	case msg := <-received:
		assert.Equal(t, "first", string(msg.Data()))
		require.NoError(t, msg.Ack())
	case <-ctx.Done():
		t.Fatal("event published before worker startup was lost")
	}
	consumer, err := bus.js.Consumer(ctx, EventsStream, name)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		info, infoErr := consumer.Info(ctx)
		return infoErr == nil && info.AckFloor.Stream == 1
	}, time.Second, 10*time.Millisecond)
	sub.Stop()
	select {
	case <-sub.(jetstream.ConsumeContext).Closed():
	case <-ctx.Done():
		t.Fatal("original consumer did not stop")
	}
	require.NoError(t, bus.nc.Flush())

	second := New("second", TypeMonitorRunSucceeded, ScopeAgent, "org", "project", "agent", time.Now())
	require.NoError(t, bus.PublishEvent(ctx, second, []byte("second")))
	require.NoError(t, bus.Setup(ctx))
	sub, err = bus.SubscribeEvents(ctx, name, func(msg Message) { received <- msg })
	require.NoError(t, err)
	t.Cleanup(sub.Stop)
	select {
	case msg := <-received:
		assert.Equal(t, "second", string(msg.Data()), "existing durable must resume without replaying acknowledged events")
		require.NoError(t, msg.Ack())
	case <-ctx.Done():
		t.Fatal("existing durable did not resume")
	}
}

// Setup creates only the listed consumers: one with no worker would hold
// every event until a worker ships, then deliver them all at once.
func TestNATSSetupProvisionsOnlyListedConsumers(t *testing.T) {
	bus, err := StartEmbedded(slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(bus.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	require.NoError(t, bus.Setup(ctx))

	stream, err := bus.js.Stream(ctx, EventsStream)
	require.NoError(t, err)
	info, err := stream.Info(ctx)
	require.NoError(t, err)
	assert.Equal(t, len(provisionedConsumers), info.State.Consumers)
}

// Items waiting out a retry delay stay unacknowledged; a backlog of them
// larger than the server's default ack-pending limit must not stop the queue.
func TestNATSQueueKeepsDeliveringBehindDelayedRetries(t *testing.T) {
	bus, err := StartEmbedded(slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(bus.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	require.NoError(t, bus.Setup(ctx))

	const backlog = 1100
	for i := range backlog {
		require.NoError(t, bus.Enqueue(ctx, QueueEventDeliveries, fmt.Sprintf("retry-%d", i), []byte("retry")))
	}
	fresh := make(chan struct{}, 1)
	sub, err := bus.Consume(ctx, QueueEventDeliveries, "delivery-test", 1, func(msg Message) {
		if string(msg.Data()) == "fresh" {
			_ = msg.Ack()
			fresh <- struct{}{}
			return
		}
		_ = msg.Retry(time.Hour)
	})
	require.NoError(t, err)
	t.Cleanup(sub.Stop)

	consumer, err := bus.js.Consumer(ctx, "AMP_EVENT_DELIVERIES", "delivery-test")
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		info, infoErr := consumer.Info(ctx)
		return infoErr == nil && info.NumAckPending == backlog
	}, 20*time.Second, 50*time.Millisecond, "every item is waiting out its retry")

	require.NoError(t, bus.Enqueue(ctx, QueueEventDeliveries, "fresh", []byte("fresh")))
	select {
	case <-fresh:
	case <-time.After(5 * time.Second):
		t.Fatal("a new item was held back by other items' retries")
	}
}

func TestNATSConnectAuthenticatesWithToken(t *testing.T) {
	srv, err := server.NewServer(&server.Options{
		Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir(),
		Authorization: "bus-token", NoSigs: true,
	})
	require.NoError(t, err)
	go srv.Start()
	require.True(t, srv.ReadyForConnections(10*time.Second))
	t.Cleanup(srv.Shutdown)
	logger := slog.New(slog.DiscardHandler)

	bus, err := Connect(ConnectOptions{URL: srv.ClientURL(), Token: "bus-token", Name: "token-test", AllowPlaintext: true}, logger)
	require.NoError(t, err)
	t.Cleanup(bus.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	require.NoError(t, bus.Setup(ctx))

	anonymous, err := Connect(ConnectOptions{URL: srv.ClientURL(), Name: "token-test", AllowPlaintext: true}, logger)
	require.NoError(t, err, "connection is retried in the background")
	t.Cleanup(anonymous.Close)
	short, cancelShort := context.WithTimeout(context.Background(), time.Second)
	t.Cleanup(cancelShort)
	assert.Error(t, anonymous.Setup(short), "a client without the token is refused")
}

// The ack timer runs from the fetch, so an item must not wait behind more
// than one send: whatever the worker count, no more wait than are being sent.
func TestNATSQueueFetchesNoMoreThanItsWorkersCanTake(t *testing.T) {
	for _, workers := range []int{1, 3, 40} {
		t.Run(fmt.Sprint(workers), func(t *testing.T) {
			bus, err := StartEmbedded(slog.New(slog.DiscardHandler))
			require.NoError(t, err)
			t.Cleanup(bus.Close)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			t.Cleanup(cancel)
			require.NoError(t, bus.Setup(ctx))
			for i := range 4 * workers {
				require.NoError(t, bus.Enqueue(ctx, QueueEventDeliveries, fmt.Sprintf("job-%d", i), []byte("job")))
			}

			slots := make(chan struct{}, workers)
			release := make(chan struct{})
			sub, err := bus.Consume(ctx, QueueEventDeliveries, "prefetch-test", workers, func(msg Message) {
				select {
				case slots <- struct{}{}:
				case <-release:
				}
				_ = msg // held unanswered, as a send in progress would be
			})
			require.NoError(t, err)
			t.Cleanup(func() { close(release); sub.Stop() })

			consumer, err := bus.js.Consumer(ctx, "AMP_EVENT_DELIVERIES", "prefetch-test")
			require.NoError(t, err)
			fetched := func() int {
				info, infoErr := consumer.Info(ctx)
				require.NoError(t, infoErr)
				return info.NumAckPending
			}
			for len(slots) < workers || fetched() <= workers { // ctx bounds the wait
				time.Sleep(10 * time.Millisecond)
			}
			for range 10 {
				require.LessOrEqual(t, fetched(), 2*workers, "at most one item waits per worker")
				time.Sleep(20 * time.Millisecond)
			}
		})
	}
}

func TestNATSConnectOverTLS(t *testing.T) {
	// The test server's certificate, valid for 127.0.0.1.
	issued := httptest.NewUnstartedServer(nil)
	issued.StartTLS()
	t.Cleanup(issued.Close)
	caFile := filepath.Join(t.TempDir(), "ca.crt")
	require.NoError(t, os.WriteFile(caFile, pem.EncodeToMemory(
		&pem.Block{Type: "CERTIFICATE", Bytes: issued.Certificate().Raw}), 0o600))
	start := func(cfg *tls.Config) string {
		srv, err := server.NewServer(&server.Options{
			Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir(), NoSigs: true,
			TLSConfig: cfg, TLSTimeout: 5,
		})
		require.NoError(t, err)
		go srv.Start()
		require.True(t, srv.ReadyForConnections(10*time.Second))
		t.Cleanup(srv.Shutdown)
		return srv.ClientURL()
	}
	secure := start(&tls.Config{MinVersion: tls.VersionTLS12, Certificates: issued.TLS.Certificates})
	plain := start(nil)

	for _, tc := range []struct {
		name string
		opts ConnectOptions
		ok   bool
	}{
		{"trusted certificate", ConnectOptions{URL: secure, CAFile: caFile}, true},
		{"unknown certificate authority", ConnectOptions{URL: secure}, false},
		{"server without TLS", ConnectOptions{URL: plain, CAFile: caFile}, false},
		{"server without TLS, allowed", ConnectOptions{URL: plain, AllowPlaintext: true}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bus, err := Connect(tc.opts, slog.New(slog.DiscardHandler))
			require.NoError(t, err, "the connection is retried in the background")
			t.Cleanup(bus.Close)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			t.Cleanup(cancel)
			err = bus.Setup(ctx)
			if tc.ok {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}
}
