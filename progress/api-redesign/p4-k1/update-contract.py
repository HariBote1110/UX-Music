import copy
import re
import yaml

path='api/openapi.yaml'
raw=open(path).read()
doc=yaml.safe_load(raw)
schemas=doc['components']['schemas']
changed_schemas=set()
changed_paths=set()
def ref(name): return {'$ref':'#/components/schemas/'+name}
def set_schema(name,value):
 schemas[name]=value
 changed_schemas.add(name)
def obj(properties,required=()): return {'type':'object','properties':properties,'required':list(required)}
def prop(name,key,value,required=False):
 schemas[name]['properties'][key]=value
 if required: schemas[name]['required'].append(key)
 changed_schemas.add(name)
def parameter(name,schema,where='query',required=False,description=None):
 p={'name':name,'in':where,'required':required,'schema':schema}
 if description: p['description']=description
 return p

def new_op(name,path,template,result,local=False,command=False,params=None):
 method='post' if command else 'get'
 op=copy.deepcopy(template)
 title=name[0].upper()+name[1:]
 op.update({'operationId':name,'x-request-schema':title+'Request','x-response-schema':result,'x-call-class':'command' if command else 'query','x-input-schema':title+'Query' if not command else title+'Path'})
 op.pop('requestBody',None)
 op['parameters']=params or []
 if local: op['x-transports']=['bridge','wails']; op['x-scopes']=['local']
 op['responses']['200']['content']['application/json']['schema']=ref(title+'Response')
 doc['paths'][path]={method:op}
 changed_paths.add(path)
 response=copy.deepcopy(schemas['GetPairingSessionResponse'])
 response['properties']['operation']['enum']=[name]
 response['properties']['result']=ref(result)
 set_schema(title+'Response',response)
 properties={}
 required=[]
 query={p['name']:copy.deepcopy(p['schema']) for p in op['parameters'] if p['in']=='query'}
 paths={p['name']:copy.deepcopy(p['schema']) for p in op['parameters'] if p['in']=='path'}
 if paths:
  set_schema(title+'Path',obj(paths,paths))
  properties['path']=ref(title+'Path'); required.append('path')
 if not command:
  set_schema(title+'Query',obj(query))
  properties['query']=ref(title+'Query')
 set_schema(title+'Request',obj(properties,required))
 schemas['OperationId']['enum'].append(name); changed_schemas.add('OperationId')
 return op

set_schema('PlaybackPositionAnchor',obj({'positionMs':{'type':'number','minimum':0},'anchoredAt':{'type':'string','format':'date-time'},'playing':{'type':'boolean'},'rate':{'type':'number','minimum':0}},['positionMs','anchoredAt','playing','rate']))
schemas['PlaybackPositionAnchor']['description']='Display anchor sampled on engine state changes, never on a timer. While playing, display positionMs + elapsed milliseconds * rate; this estimate must not drive queue transitions or playback decisions.'
entry=copy.deepcopy(schemas['QueueEntryId']); entry['nullable']=True
prop('PlaybackSession','currentEntryId',entry,True)
prop('PlaybackSession','volume',{'type':'number','minimum':0,'maximum':1},True)
prop('PlaybackSession','positionAnchor',ref('PlaybackPositionAnchor'),True)
prop('QueueEntry','playPosition',{'type':'integer','minimum':0,'maximum':9007199254740991,'description':'Zero-based position in the Go-resolved play order. position always refers to original order.'},True)
order={'type':'string','enum':['original','play'],'default':'original'}
prop('GetQueueQuery','order',order)
prop('QueuePageQuery','order',order)
queue_path='/v1/playback-sessions/{id}/queue'
doc['paths'][queue_path]['get']['parameters'].append(parameter('order',order)); changed_paths.add(queue_path)
target={'type':'string','enum':['host'],'description':'host returns the open session whose targetDeviceId is the host device, including its controller read model in one call.'}
prop('ListPlaybackSessionsQuery','target',target)
ps_path='/v1/playback-sessions'
doc['paths'][ps_path]['get']['parameters'].append(parameter('target',target)); changed_paths.add(ps_path)
schemas['CollectionRef']['properties']['kind']['enum'].append('artist')
schemas['CollectionRef']['description']='Go pins revision before building. album/playlist/artist/recommendation require id; libraryQuery requires query. artist uses the revision from listArtists. A stale referenced collection fails with precondition_failed.'; changed_schemas.add('CollectionRef')
schemas['QueueSource']['discriminator']['mapping']['artist']='#/components/schemas/CollectionRef'; changed_schemas.add('QueueSource')
schemas['QueueReplace']['description']='Collection sources apply the Go-owned shuffle preference for <kind>:<id> (on/off/inherit); inherit or an absent preference uses PlaybackSettings.defaultShuffle. Inline sources preserve the session policy. startTrackIndex selects an occurrence in original collection order, before shuffling.'; changed_schemas.add('QueueReplace')
recommendation_template=doc['paths']['/v1/playlist-recommendations']['get']
params=[parameter('id',{'type':'string','minLength':1},'path',True)]+[copy.deepcopy(p) for p in recommendation_template['parameters'] if p['name'] in ['cursor','limit','snapshotRevision']]
op=new_op('listPlaylistRecommendationTracks','/v1/playlist-recommendations/{id}/tracks',recommendation_template,'TrackPage',params=params)
op['description']='Tracks in the recommendation selection order, using the same Track shape as listTracks. TracksPageRef cursor and selectionVersion bind the daily selection; a stale selection must be fetched again.'
inv_template=doc['paths']['/v1/local/pairing-invitations']['get']
params=[copy.deepcopy(p) for p in inv_template['parameters'] if p['name'] in ['cursor','limit','snapshotRevision']]
page=copy.deepcopy(schemas['PairingInvitationPage']); page['properties']['items']['items']=ref('PairingSession'); set_schema('PairingSessionPage',page)
op=new_op('listPairingSessions','/v1/local/pairing-sessions',inv_template,'PairingSessionPage',local=True,params=params)
op['description']='Lists pending, unexpired code sessions awaiting local host approval, with invitationId and candidate. Approved and terminal sessions are excluded. Sessions are ephemeral and end on host restart.'
for verb in ['approve','reject']:
 op=new_op(verb+'PairingSession','/v1/local/pairing-sessions/{id}/'+verb,inv_template,'PairingSession',local=True,command=True,params=[parameter('id',ref('SessionId'),'path',True)])
 op['description']='Local host '+verb+' decision bound to the immutable invitation, candidate and nonce. Approval permits code confirmation; rejection cancels the invitation and prevents confirmation. Repeated identical decisions are idempotent; terminal or expired sessions cannot be approved.'
schemas['PairingSession']['properties']['state']['enum'].insert(1,'approved')
prop('PairingSession','invitationId',ref('InvitationId'))
prop('PairingSession','candidate',ref('DeviceCandidate'))
schemas['PairingSession']['description']='Public state only; invitationId and candidate are projected only to local principals. The unguessable session identifier binds invitation, candidate and nonce. Code confirmation requires local approvePairingSession first. No code or credential is returned.'
schemas['PairingConfirm']['description']='Candidate confirms the displayed code after local host approval. sessionId must match the path id; a pending approval returns resource_busy without consuming an attempt.'; changed_schemas.add('PairingConfirm')
schemas['PairingInvitation']['description']='Local only. QR expires after 300 seconds, code after 120 seconds. Display authorises one QR redemption; code sessions additionally require local approvePairingSession. Secret consumption, registration and receipt commit atomically. Five failed attempts expire the invitation. Public pairing is limited to 10 attempts per source IP per minute and 60 per host per minute, with one concurrent candidate per invitation.'; changed_schemas.add('PairingInvitation')
# Replace only modified YAML blocks so unrelated contract formatting is preserved.
def dump(value,indent): return '\n'.join(' '*indent+line if line else line for line in yaml.safe_dump(value,sort_keys=False,allow_unicode=True,width=110).rstrip().splitlines())+'\n'
for name in sorted(changed_schemas):
 block=dump({name:schemas[name]},4)
 pattern=r'^    '+re.escape(name)+r':\n.*?(?=^    [A-Za-z0-9_]+:|\Z)'
 if re.search(pattern,raw,re.M|re.S): raw=re.sub(pattern,lambda _:block,raw,count=1,flags=re.M|re.S)
 else: raw+='\n'+block
for name in sorted(changed_paths):
 block=dump({name:doc['paths'][name]},2)
 pattern=r'^  '+re.escape(name)+r':\n.*?(?=^  /|^components:)'
 if re.search(pattern,raw,re.M|re.S): raw=re.sub(pattern,lambda _:block,raw,count=1,flags=re.M|re.S)
 else: raw=raw.replace('components:\n',block+'components:\n',1)
open(path,'w').write(raw)
