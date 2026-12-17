// Copyright 2026 Cloudbase Solutions SRL
//
//     Licensed under the Apache License, Version 2.0 (the "License"); you may
//     not use this file except in compliance with the License. You may obtain
//     a copy of the License at
//
//          http://www.apache.org/licenses/LICENSE-2.0
//
//     Unless required by applicable law or agreed to in writing, software
//     distributed under the License is distributed on an "AS IS" BASIS, WITHOUT
//     WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied. See the
//     License for the specific language governing permissions and limitations
//     under the License.
package websocket

import (
    "context"
    "fmt"
    "sync"
    "testing"
    "time"

    "github.com/stretchr/testify/require"
)

func TestHubConcurrentRegisterUnregisterAndBroadcast(t *testing.T) {
    ctx, cancel := context.WithCancel(context.Background())
    defer cancel()

    hub := NewHub(ctx)
    require.NoError(t, hub.Start())

    var wg sync.WaitGroup
    const workers = 8
    const iterations = 200

    for w := 0; w < workers; w++ {
        wg.Add(1)
        go func(workerID int) {
            defer wg.Done()
            for i := 0; i < iterations; i++ {
                client := &Client{
                    id: fmt.Sprintf("client-%d-%d", workerID, i),
                }
                _ = hub.Register(client)
                _ = hub.Unregister(client)
            }
        }(w)
    }

    wg.Add(1)
    go func() {
        defer wg.Done()
        payload := []byte("broadcast-event")
        for i := 0; i < iterations*workers; i++ {
            _, _ = hub.Write(payload)
        }
    }()

    wg.Wait()
    require.NoError(t, hub.Stop())
}

func TestHubBroadcastDeliversToRunningClient(t *testing.T) {
    ctx, cancel := context.WithCancel(context.Background())
    defer cancel()

    hub := NewHub(ctx)
    require.NoError(t, hub.Start())
    defer func() {
        require.NoError(t, hub.Stop())
    }()

    active := &Client{
        id:   "active-client",
        send: make(chan []byte, 4),
    }
    active.running.Store(true)
    require.NoError(t, hub.Register(active))

    want := []byte("hello-ws")
    n, err := hub.Write(want)
    require.NoError(t, err)
    require.Equal(t, len(want), n)

    select {
    case got := <-active.send:
        require.Equal(t, want, got)
    case <-time.After(2 * time.Second):
        t.Fatal("timed out waiting for broadcast message")
    }
}

func TestHubStopWaitsForRunLoopExit(t *testing.T) {
    hub := NewHub(context.Background())
    require.NoError(t, hub.Wait())
    require.NoError(t, hub.Start())

    require.NoError(t, hub.Stop())

    select {
    case <-hub.closed:
    default:
        t.Fatal("expected hub.closed to be closed before Stop returned")
    }

    require.NoError(t, hub.Wait())
    require.NoError(t, hub.Stop())
}

func TestHubUnregisterNilMapEntrySafe(t *testing.T) {
    hub := NewHub(context.Background())
    hub.mux.Lock()
    hub.clients["ghost"] = nil
    hub.mux.Unlock()

    require.NotPanics(t, func() {
        require.NoError(t, hub.Unregister(&Client{id: "ghost"}))
    })

    hub.mux.Lock()
    _, exists := hub.clients["ghost"]
    hub.mux.Unlock()
    require.False(t, exists)
}
