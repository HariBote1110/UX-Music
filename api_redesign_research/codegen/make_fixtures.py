"""Recreate shared fixtures without defining the contract."""
import json
from pathlib import Path
root = Path(__file__).parent / 'fixtures'
manifest = []
def add(schema, case, value, expectation='accept'):
    path = f"{'invalid' if expectation == 'reject' else 'valid'}/{schema}.{case}.json"
    (root / path).write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n')
    manifest.append(dict(file=path, schema=schema, expectation=expectation))
track = dict(id='track_opaque', revision='9007199254740993', title='音楽 café', artists=['演奏者'], source=dict(kind='file', fileExtension='flac'), availability='local')
add('Track', 'local', track)
add('Track', 'youtube', dict(track, source=dict(kind='youtube', videoId='video', canonicalUrl='https://youtube.com/watch?v=video'), availability='officialPlayerRequired', albumId='album', artworkId='art', durationSeconds=123.5))
add('Track', 'precision', dict(track, durationSeconds=0.123456789012345))
add('Track', 'extra', dict(track, futureField='preserve-me'))
for schema in ['TrackMetadataPatchNullable', 'TrackMetadataPatchActions']:
    add(schema, 'omitted', {})
    for field, value in [('title', '新しい題'), ('albumId', 'album_opaque'), ('durationSeconds', 42.5)]:
        add(schema, field+'-null', {field: None if schema.endswith('Nullable') else dict(kind='clear')})
        # The requested action strategy uses SetString for every field.
        add(schema, field+'-value', {field: value if schema.endswith('Nullable') else dict(kind='set', value=str(value))})
validation = dict(kind='validation', fields=[dict(path='title', reason='required')])
capability = dict(kind='capability', capability='discRip', reason='deviceAbsent')
error = dict(code='invalid_request', message='入力エラー', retryable=False, details=validation)
add('ApiError', 'validation', error)
add('ApiError', 'capability', dict(error, code='capability_unavailable', details=capability))
request = dict(apiMajor=1, requestId='12345678-1234-4234-8234-123456789abc')
add('CallRequest', 'invoke', dict(request, operation='listTracks', payload={'limit': 2}))
add('CallResponse', 'success', dict(request, kind='success', operation='listTracks', result=dict(items=[track])))
add('CallResponse', 'failure', dict(request, kind='failure', error=error))
event = dict(apiMajor=1, eventId='event', topic='queue', cursor='opaque:cursor/==', occurredAt='2026-11-02T01:02:03Z')
add('EventEnvelope', 'queue', dict(event, payload=dict(kind='queue.changed', queueRevision='27')))
add('EventEnvelope', 'job', dict(event, topic='jobs', payload=dict(kind='job.progressed', jobId='job', progress=dict(stage='scan', itemsDone=2, itemsTotal=8))))
add('EventEnvelope', 'unknown', dict(event, payload=dict(kind='future.event', extra=42)), 'acceptUnknown')
add('Job', 'scan', dict(id='job', state='succeeded', result=dict(kind='scan', tracksAdded=3)))
add('Job', 'discRip', dict(id='job', state='partiallySucceeded', result=dict(kind='discRip', tracksRipped=2, artworkWarning='未取得')))
add('MediaResolution', 'ready', dict(kind='ready', assetId='asset', renditionId='original', contentType='audio/flac', byteSize='9007199254740995', url='https://example.test/media'))
add('MediaResolution', 'preparing', dict(kind='preparing', jobId='job'))
add('MediaResolution', 'unavailable', dict(kind='unavailable', reason='missing'))
add('TrackPage', 'page', dict(items=[track], nextCursor='next:opaque'))
add('Track', 'missing-discriminator', dict(track, source=dict(fileExtension='flac')), 'reject')
missing = dict(track); del missing['title']
add('Track', 'missing-required', missing, 'reject')
add('Track', 'source-missing-required', dict(track, source=dict(kind='file')), 'reject')
add('CallRequest', 'missing-required', dict(request, payload={}), 'reject')
add('Track', 'revision-nondigit', dict(track, revision='12x'), 'reject')
add('Track', 'nan-string', dict(track, durationSeconds='NaN'), 'reject')
add('Track', 'invalid-enum', dict(track, availability='unknown'), 'reject')
add('TrackMetadataPatchActions', 'missing-value', dict(title=dict(kind='set')), 'reject')
add('TrackMetadataPatchActions', 'literal-null', dict(title=None), 'reject')
(root/'manifest.json').write_text(json.dumps(manifest, indent=2)+'\n')
