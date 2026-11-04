from pathlib import Path

def edit(path,a,b):
 p=Path(path); s=p.read_text(); assert a in s,(path,a[:70]); p.write_text(s.replace(a,b,1))
# Route through the existing typed ports.
ops=[('Playlist','ListPlaylistRecommendationTracks','TrackPage'),('Pairing','ListPairingSessions','PairingSessionPage'),('Pairing','ApprovePairingSession','PairingSession'),('Pairing','RejectPairingSession','PairingSession')]
for port,name,result in ops:
 edit('internal/application/ports.go',f'type {port}Service interface {{',f'type {port}Service interface {{\n\t{name}(context.Context, Caller, apitypes.{name}Request) (apitypes.{result}, error)')
 op=name[0].lower()+name[1:]
 edit('internal/application/facade.go','\tf := &Facade{deps: deps, routes: map[string]route{}}',f'''\tf := &Facade{{deps: deps, routes: map[string]route{{}}}}
\tf.routes["{op}"] = route{{port: deps.{port}, handler: bind(f, "{op}", func(ctx context.Context, caller Caller, input apitypes.{name}Request) (apitypes.{result}, error) {{
 return deps.{port}.{name}(ctx, caller, input)
 }})}}''')
 if port=='Pairing':
  edit('internal/phase3adapters/ports.go','\tcase "confirmPairingSession":',f'\tcase "{op}":\n\t\treturn availability(p.c.pairing, op)\n\tcase "confirmPairingSession":')
  with Path('internal/phase3adapters/ports.go').open('a') as f:f.write(f'''\nfunc (p *pairingPort) {name}(ctx context.Context, c application.Caller, q api.{name}Request) (api.{result}, error) {{
 return p.c.pairing.{name}(ctx,c,q)
}}
''')
 with Path('internal/application/facade_test.go').open('a') as f:f.write(f'''\nfunc (p *fakePorts) {name}(ctx context.Context, caller Caller, input apitypes.{name}Request) (apitypes.{result}, error) {{
 var out apitypes.{result}
 raw, err := p.result(ctx, "{op}", "{result}", input)
 if err == nil {{ err = json.Unmarshal(raw, &out) }}
 return out, err
}}
''')
# Session snapshot is persisted together with the engine runtime, not advanced by reads.
edit('internal/playback/core.go','\tt.session.PendingDirectiveCount = len(t.pending)','\tt.projectController()\n\tt.session.PendingDirectiveCount = len(t.pending)')
edit('internal/playback/core.go','\t\t\tt.previousRevision = t.session.Revision','\t\t\tt.advancePositionAnchor()\n\t\t\tt.previousRevision = t.session.Revision')
# Host-filter pages bind the cursor and filter before slicing.
edit('internal/playback/reads.go','\tafter, limit, err := c.page(caller, "sessions", s.Revision(), query(r.Query))',''' resource := "sessions"
 host := r.Query != nil && r.Query.Target != nil
 if host { if *r.Query.Target != "host" { return api.PlaybackSessionPage{}, apicore.InvalidRequest() }; resource += "/host" }
 after, limit, err := c.page(caller, resource, s.Revision(), query(r.Query))''')
edit('internal/playback/reads.go','\tes, next := s.List(storage.PlaybackSessions, repository.ListOptions{After: after, Limit: limit})',''' sessions, err := all[api.PlaybackSession](s, storage.PlaybackSessions)
 if err != nil { return api.PlaybackSessionPage{}, err }
 filtered := []api.PlaybackSession{}
 for _, v := range sessions { if v.SessionId > after && (!host || v.TargetDeviceId == c.options.HostDeviceID && v.State == "open") { filtered = append(filtered,v) } }
 sort.Slice(filtered,func(i,j int) bool { return filtered[i].SessionId < filtered[j].SessionId })
 end := min(limit,len(filtered))''')
edit('internal/playback/reads.go','c.cursor(caller, "sessions", s.Revision(), after)','c.cursor(caller, resource, s.Revision(), after)')
edit('internal/playback/reads.go','''\tfor _, e := range es {
\t\tvar v api.PlaybackSession
\t\tif err = json.Unmarshal(e.Value, &v); err != nil {
\t\t\treturn p, err
\t\t}
\t\tp.Items = append(p.Items, c.engineProjection(caller, v))
\t}
\tif next != "" {
\t\tp.NextCursor = ptr(c.cursor(caller, "sessions", s.Revision(), next))
\t}''',''' for _, v := range filtered[:end] { p.Items = append(p.Items,c.engineProjection(caller,v)) }
 if end < len(filtered) { p.NextCursor = ptr(c.cursor(caller,resource,s.Revision(),filtered[end-1].SessionId)) }''')
edit('internal/playback/reads.go','\tafter, limit, err := c.page(caller, "queue/"+r.Path.Id, q.QueueRevision, query(r.Query))',''' resource := "queue/"+r.Path.Id
 order := "original"
 if r.Query != nil && r.Query.Order != nil { order = string(*r.Query.Order) }
 if order != "original" && order != "play" { return api.QueueEntryPage{}, apicore.InvalidRequest() }
 if order == "play" { resource += "/play" }
 positions := map[string]int{}
 for i,id := range q.PlayOrder { positions[id]=i }
 for i := range q.Entries { q.Entries[i].PlayPosition = positions[q.Entries[i].EntryId] }
 if order == "play" { sort.Slice(q.Entries,func(i,j int)bool { return q.Entries[i].PlayPosition < q.Entries[j].PlayPosition }) }
 after, limit, err := c.page(caller, resource, q.QueueRevision, query(r.Query))''')
p=Path('internal/playback/reads.go');s=p.read_text().replace('c.cursor(caller, "queue/"+r.Path.Id,','c.cursor(caller, resource,');p.write_text(s)
# Apply collection preferences in the same repository snapshot as queue replacement.
edit('internal/playback/queue.go','\t\tt.order()\n\t\tt.queueUpdated()','''  if kind,_ := r.Body.Source.Discriminator(); kind != "inlineTrackIds" {
   ref,err := r.Body.Source.AsCollectionRef(); if err != nil { return api.QueueSnapshot{}, apicore.InvalidRequest() }
   if err := t.applyCollectionShuffle(ref); err != nil { return api.QueueSnapshot{},err }
  }
\t\tt.order()
\t\tt.queueUpdated()''')
# Artist refs are used by the migrating clients as well.
edit('internal/playback/queue.go','\tcase "recommendation", "libraryQuery":',''' case "artist":
  if ref.Id == nil { return nil,apicore.InvalidRequest() }
  if ref.Revision != t.snap.Revision() { return nil,precondition(t.snap.Revision(),"collection_changed") }
  artist,ok,err := read[api.Artist](t.snap,storage.Artists,*ref.Id)
  if err != nil { return nil,err }; if !ok { return nil,apicore.NotFound() }
  tracks,err := all[api.Track](t.snap,storage.Tracks); if err != nil { return nil,err }
  ids:=[]string{}
  for _,track := range tracks { if slices.Contains(track.ArtistIds,artist.Id) { ids=append(ids,track.Id) } }
  return ids,nil
\tcase "recommendation", "libraryQuery":''')
