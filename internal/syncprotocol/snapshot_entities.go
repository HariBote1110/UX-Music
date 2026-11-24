package syncprotocol

import (
	"encoding/json"
	"strings"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// entityIterator retains at most one repository page.
type entityIterator struct {
	snap              repository.Snapshot
	collection, after string
	page              []repository.Entity
	index             int
	done              bool
}

func (i *entityIterator) next() (repository.Entity, bool, error) {
	for i.index == len(i.page) {
		if i.done {
			return repository.Entity{}, false, nil
		}
		var next string
		i.page, next = i.snap.List(i.collection, repository.ListOptions{After: i.after, Limit: 200})
		i.index = 0
		i.done = next == ""
		i.after = next
		if e := i.snap.Err(); e != nil {
			return repository.Entity{}, false, failure(e)
		}
	}
	v := i.page[i.index]
	i.index++
	return v, true, nil
}
func (s *Service) walkSyncEntities(snap repository.Snapshot, kind string, visit func(api.SyncEntity) error) error {
	col := entityCollections[kind]
	live := entityIterator{snap: snap, collection: col}
	dead := entityIterator{snap: snap, collection: storage.Tombstones}
	nextDead := func() (api.TombstoneRecord, bool, error) {
		for {
			v, ok, e := dead.next()
			if e != nil || !ok {
				return api.TombstoneRecord{}, ok, e
			}
			if !strings.HasPrefix(v.ID, col+"/") {
				continue
			}
			var t api.TombstoneRecord
			if json.Unmarshal(v.Value, &t) != nil {
				return t, false, apicore.InternalError()
			}
			return t, true, nil
		}
	}
	l, hasLive, e := live.next()
	if e != nil {
		return e
	}
	d, hasDead, e := nextDead()
	if e != nil {
		return e
	}
	visitDead := func() error {
		owner := s.options.HostDeviceID()
		if d.OwnerDeviceId != nil {
			owner = *d.OwnerDeviceId
		}
		v := api.SyncEntity{EntityId: d.EntityId, EntityType: api.SyncEntityEntityType(kind), OwnerDeviceId: owner, OwnerRevision: d.Revision, Deleted: true}
		if e := visit(v); e != nil {
			return e
		}
		var err error
		d, hasDead, err = nextDead()
		return err
	}
	for hasLive || hasDead {
		if hasLive && (!hasDead || l.ID <= d.EntityId) {
			v, ok, e := s.syncEntity(snap, kind, l.ID, l.Value)
			if e != nil {
				return e
			}
			if ok {
				if e = visit(v); e != nil {
					return e
				}
				// The live entity supersedes its tombstone.
				if hasDead && l.ID == d.EntityId {
					d, hasDead, e = nextDead()
					if e != nil {
						return e
					}
				}
			} else if hasDead && l.ID == d.EntityId {
				// The live entity cannot be emitted (for example an oversized
				// playlist); its deletion must still reach the peer, so emit the
				// tombstone instead of discarding it.
				if e = visitDead(); e != nil {
					return e
				}
			}
			l, hasLive, e = live.next()
			if e != nil {
				return e
			}
		} else {
			if e = visitDead(); e != nil {
				return e
			}
		}
	}
	return nil
}
