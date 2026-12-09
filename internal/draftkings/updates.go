package draftkings

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
)

const streamResyncInterval = time.Minute

type subscription struct {
	Entity         string `json:"entity"`
	Query          string `json:"query"`
	IncludeMarkets string `json:"includeMarkets"`
	Locale         string `json:"locale"`
}

func (r rawResponse) eventsSubscription() (subscription, bool) {
	for _, key := range slices.Sorted(maps.Keys(r.SubscriptionPartials)) {
		sub := r.SubscriptionPartials[key]
		if sub.Entity == "events" && strings.Contains(sub.Query, "88808") && strings.Contains(sub.IncludeMarkets, "4518") {
			return sub, true
		}
	}

	return subscription{}, false
}

type records struct {
	Events     []json.RawMessage `json:"events"`
	Markets    []json.RawMessage `json:"markets"`
	Selections []json.RawMessage `json:"selections"`
}

type delta struct {
	Add    records `json:"add"`
	Change records `json:"change"`
	Remove struct {
		Events     []string `json:"events"`
		Markets    []string `json:"markets"`
		Selections []string `json:"selections"`
	} `json:"remove"`
}

func (c *Client) stream(ctx context.Context, snapshot rawResponse, sub subscription) error {
	session, cancel := context.WithTimeout(ctx, streamResyncInterval)
	defer cancel()

	body, err := json.Marshal(sub)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(session, http.MethodPost, c.streamURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")

	client := http.Client{
		Transport: &http.Transport{ResponseHeaderTimeout: 7 * time.Second},
	}
	defer client.CloseIdleConnections()
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("DraftKings sidecar stream returned HTTP %d", response.StatusCode)
	}
	c.cache.startStreaming()

	updates := bufio.NewScanner(response.Body)
	updates.Buffer(make([]byte, 16*1024), 2*1024*1024)
	for updates.Scan() {
		var update delta
		if err := json.Unmarshal(updates.Bytes(), &update); err != nil {
			return err
		}
		if err := snapshot.apply(update); err != nil {
			return err
		}
		games, err := normalize(snapshot)
		if err != nil {
			return err
		}
		c.cache.store(games, http.StatusOK, 0, true)
	}
	if errors.Is(session.Err(), context.DeadlineExceeded) {
		return nil
	}
	if err := updates.Err(); err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}

func (r *rawResponse) apply(d delta) error {
	if err := applyRecords(&r.Events, d.Add.Events, d.Change.Events, d.Remove.Events, func(e rawEvent) string { return e.ID }); err != nil {
		return err
	}
	if err := applyRecords(&r.Markets, d.Add.Markets, d.Change.Markets, d.Remove.Markets, func(m rawMarket) string { return m.ID }); err != nil {
		return err
	}
	return applyRecords(&r.Selections, d.Add.Selections, d.Change.Selections, d.Remove.Selections, func(s rawSelection) string { return s.ID })
}

// Changes are partial objects. Decode into a fresh copy so a patched points
// value cannot modify a price already published in the snapshot cache.
func applyRecords[T any](rows *[]T, added, changed []json.RawMessage, removed []string, idOf func(T) string) error {
	next := slices.Clone(*rows)
	for _, patch := range changed {
		var key struct{ ID string }
		if err := json.Unmarshal(patch, &key); err != nil {
			return err
		}
		i := slices.IndexFunc(next, func(row T) bool { return idOf(row) == key.ID })
		if key.ID == "" || i < 0 {
			return fmt.Errorf("DraftKings update refers to an unknown record")
		}
		body, err := json.Marshal(next[i])
		if err != nil {
			return err
		}
		var row T
		if err := json.Unmarshal(body, &row); err != nil {
			return err
		}
		if err := json.Unmarshal(patch, &row); err != nil {
			return err
		}
		next[i] = row
	}
	for _, body := range added {
		var row T
		if err := json.Unmarshal(body, &row); err != nil {
			return err
		}
		id := idOf(row)
		if id == "" {
			return fmt.Errorf("DraftKings added a record without an ID")
		}
		var replacement struct {
			ReplacedSelectionID string `json:"replacedSelectionId"`
		}
		if err := json.Unmarshal(body, &replacement); err != nil {
			return err
		}
		if replacement.ReplacedSelectionID != "" && replacement.ReplacedSelectionID != id {
			removed = append(removed, replacement.ReplacedSelectionID)
		}
		i := slices.IndexFunc(next, func(row T) bool { return idOf(row) == id })
		if i < 0 {
			next = append(next, row)
		} else {
			next[i] = row
		}
	}
	*rows = slices.DeleteFunc(next, func(row T) bool { return slices.Contains(removed, idOf(row)) })
	return nil
}
