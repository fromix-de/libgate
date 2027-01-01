package store

import (
	"context"
	"errors"
	"net/netip"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func networkStore(t *testing.T) *Store {
	t.Helper()
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "test.db"), time.Second, Schema{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}

func TestNetworks(t *testing.T) {
	ctx, now := context.Background(), time.Unix(1_800_000_000, 0)
	db := networkStore(t)
	q := db.Q()
	var groups []int64
	for _, name := range []string{"Clients", "Servers"} {
		id, err := q.CreateGroup(ctx, name, "", now)
		if err != nil {
			t.Fatal(err)
		}
		groups = append(groups, id)
	}
	wide := Network{Prefix: netip.MustParsePrefix("10.1.0.0/16"), Name: "Site", Active: true, CreatedBy: "admin", CreatedAt: now, GroupIDs: groups}
	narrow := Network{Prefix: netip.MustParsePrefix("10.1.2.0/24"), Active: true, ExpiresAt: now.Add(time.Hour), CreatedBy: "admin", CreatedAt: now,
		GroupIDs: groups[:1], Excluded: []netip.Addr{netip.MustParseAddr("10.1.2.9"), netip.MustParseAddr("10.1.2.10")}}
	for _, network := range []*Network{&narrow, &wide} {
		var err error
		if network.ID, err = q.CreateNetwork(ctx, *network); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := q.CreateNetwork(ctx, wide); !errors.Is(err, ErrConflict) {
		t.Errorf("the same network twice: %v", err)
	}
	list, err := q.ListNetworks(ctx)
	if err != nil || len(list) != 2 || list[0].ID != wide.ID || !slices.Equal(list[0].GroupIDs, groups) || !slices.Equal(list[1].Excluded, narrow.Excluded) {
		t.Fatalf("ListNetworks = %+v, %v", list, err)
	}
	for address, want := range map[string]int64{"10.1.2.3": narrow.ID, "10.1.2.9": wide.ID, "10.1.3.1": wide.ID, "10.2.0.1": 0} {
		if got, _ := NarrowestNetwork(list, netip.MustParseAddr(address)); got.ID != want {
			t.Errorf("NarrowestNetwork(%s) = %d, want %d", address, got.ID, want)
		}
	}

	later := now.Add(2 * time.Hour)
	if count, err := q.CountExpiredNetworks(ctx, now); err != nil || count != 0 {
		t.Errorf("expired before the end: %d, %v", count, err)
	}
	if count, err := q.CountExpiredNetworks(ctx, later); err != nil || count != 1 {
		t.Errorf("expired after the end: %d, %v", count, err)
	}
	if ended, err := q.EndExpiredNetworks(ctx, later); err != nil || ended != 1 {
		t.Errorf("EndExpiredNetworks = %d, %v", ended, err)
	}
	if active, err := q.ActiveNetworks(ctx, now); err != nil || len(active) != 1 || active[0].ID != wide.ID {
		t.Errorf("ActiveNetworks = %+v, %v", active, err)
	}
	if err := q.SetNetworkExpiry(ctx, narrow.ID, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if got, err := q.NetworkByID(ctx, narrow.ID); err != nil || !got.ActiveAt(later) || !got.Permanent() {
		t.Errorf("renewed network = %+v, %v", got, err)
	}

	narrow.Name, narrow.GroupIDs, narrow.Excluded = "Lab", groups[1:], nil
	if err := q.UpdateNetwork(ctx, narrow); err != nil {
		t.Fatal(err)
	}
	if got, err := q.NetworkByID(ctx, narrow.ID); err != nil || got.Name != "Lab" || !slices.Equal(got.GroupIDs, groups[1:]) || len(got.Excluded) != 0 {
		t.Errorf("updated network = %+v, %v", got, err)
	}
	// A deleted group leaves the network without it.
	if err := q.DeleteGroup(ctx, groups[1]); err != nil {
		t.Fatal(err)
	}
	if got, err := q.NetworkByID(ctx, wide.ID); err != nil || !slices.Equal(got.GroupIDs, groups[:1]) {
		t.Errorf("network after the group was deleted = %+v, %v", got, err)
	}
	if err := q.DeleteNetwork(ctx, wide.ID); err != nil {
		t.Fatal(err)
	}
	if err := q.DeleteNetwork(ctx, wide.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete a missing network: %v", err)
	}
}

func TestTouchClientStopsAtTheLimit(t *testing.T) {
	ctx, q, now := t.Context(), open(t, filepath.Join(t.TempDir(), "test.db"), Schema{}).Q(), time.Unix(1_800_000_000, 0)
	for _, address := range []string{"2001:db8::1", "2001:db8::2"} {
		if _, err := q.touchClient(ctx, address, now, true, 2); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := q.touchClient(ctx, "2001:db8::3", now, true, 2); !errors.Is(err, ErrNotFound) {
		t.Errorf("one more host: %v", err)
	}
	if _, err := q.touchClient(ctx, "2001:db8::1", now.Add(time.Hour), true, 2); err != nil {
		t.Errorf("a known host: %v", err)
	}
}
