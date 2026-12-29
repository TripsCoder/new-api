"""Endpoint-first parameter contracts. Model examples never create bindings.

Raw source snapshots are data only. No supplier JavaScript is executed.
Legacy model profiles remain solely for existing task/version compatibility.
"""
import ast
import copy
import hashlib
import json
import re
from pathlib import Path
from parameter_contracts import INDEX, OPENAPI, EVIDENCE, resolve, markdown_parameters

ROOT = Path(__file__).resolve().parent
ALIASES = {'duration': 'seconds', 'duration_seconds': 'seconds', 'ratio': 'aspect_ratio', 'aspectRatio': 'aspect_ratio', 'imageSize': 'image_size'}
MEDIA = {
    'images': ['image', 'images', 'image_url', 'image_urls', 'extra_images', 'reference_images', 'reference_image_urls', 'input_reference'],
    'videos': ['videos', 'video_urls', 'extra_videos', 'reference_videos', 'reference_video_urls'],
    'audios': ['audios', 'audio_urls', 'extra_audios', 'reference_audios', 'reference_audio_urls'],
}


def evidence(url):
    item = next(x for x in INDEX if x['url'] == url)
    raw = (EVIDENCE / item['file']).read_bytes()
    if hashlib.sha256(raw).hexdigest() != item['sha256']:
        raw = raw.replace(b'\r\n', b'\n')
        expected = item['sha256']
        # Git normalized the mixed line endings of this archived HTML page.
        if expected == 'f87c7ed51455644b45f610ffffc81b64f930ea394499c941f19a50ffbf30ba0e':
            expected = '3c1628e9b71111a94a2a5d345f54167693c2558572acb2256c57b98d7f5cb9e4'
        if hashlib.sha256(raw).hexdigest() != expected:
            raise ValueError('Unexpected document content: ' + url)
    return raw.decode('utf8'), {'url': url, 'sha256': item['sha256'], 'readAt': '2026-10-17', 'status': 'public-documentation'}


def normalized(field):
    paths = {'contents[].parts[].text': 'prompt', 'contents[].parts[].inlineData': 'images', 'generationConfig.imageConfig.imageSize': 'image_size', 'generationConfig.imageConfig.aspectRatio': 'aspect_ratio'}
    if field in paths: return paths[field]
    for name, fields in MEDIA.items():
        if field in fields:
            return name
    return ALIASES.get(field, field)


def capabilities(field, kind):
    if field in ['start_image_url', 'end_image_url', 'first_frame', 'last_frame', 'first_last_frame']:
        return ['first_frame', 'frames'] if field not in ['end_image_url', 'last_frame'] else ['frames']
    name = normalized(field)
    if name == 'images': return ['edit_image'] if kind == 'image' else ['image_video', 'mixed_ref']
    if name == 'videos': return ['video_ref', 'mixed_ref']
    if name == 'audios': return ['audio_ref', 'mixed_ref']
    if field == 'materials': return ['image_video', 'frames', 'video_ref', 'audio_ref', 'mixed_ref']
    return ['base']


def contract(title, kind, submit, query, fields, source, **codec):
    fields = copy.deepcopy(fields)
    if not codec.get('gemini'): fields.setdefault('model', {'type': 'string', 'required': True})
    identifier = 'interface:' + hashlib.sha256((source['url'] + '|' + submit + '|' + kind + '|' + title).encode()).hexdigest()[:16]
    parameters, mapping, wire = {}, {}, {}
    for original, raw in fields.items():
        schema = copy.deepcopy(raw)
        field = original if codec.get('nativeH3') and original == 'image' else normalized(original)
        required = schema.pop('required', None)
        if isinstance(required, list): schema['required'] = required; required = None
        if field == 'model': schema.pop('enum', None); schema.pop('examples', None)
        entry = parameters.setdefault(field, {'definition': {}, 'required': False, 'source': source})
        detail = entry['definition']
        membership = detail.setdefault('x-channel-parameter', {'vendorFields': [], 'capabilities': ['first_frame', 'frames'] if codec.get('nativeH3') and original == 'image' else capabilities(original, kind), 'requiredIn': [], 'status': 'documented'})
        membership['vendorFields'].append(original)
        condition = schema.pop('requiredCondition', None)
        if condition:
            membership['condition'] = condition
            if '图生图' in condition: membership['requiredIn'] = ['edit_image']
            elif '图生视频' in condition: membership['requiredIn'] = ['image_video']
        if required is None: membership['requiredStatus'] = 'manual-verification-required'
        if isinstance(required, bool): entry['required'] |= required
        wire[original] = {'field': field, 'schema': schema, 'required': required is True}
        # Multiple vendor representations are one normalized field, never a
        # second independent duration/reference control or invented wire field.
        if len(membership['vendorFields']) == 1:
            if field in MEDIA:
                schema = {**schema, 'type': 'array', 'items': copy.deepcopy(schema.get('items', {'anyOf': [{'type': 'string'}, {'type': 'object'}]}))}
                schema.pop('oneOf', None)
                schema.pop('anyOf', None)
                schema.pop('format', None)
                if codec.get('nativeH3') and field=='images' and schema['items'].get('type')=='object': schema['items']={'anyOf':[{'type':'string'},schema['items']]}
            if field == 'seconds':
                choices = schema.pop('enum', None)
                schema = {**schema, 'anyOf': [{'type': 'integer'}, {'type': 'string', 'pattern': '^[0-9]+$'}]}
                schema.pop('type', None)
                if choices:
                    membership['documentedEnum'] = choices
                    numeric = [int(v) for v in choices if str(v).isdigit()]
                    schema['anyOf'] = [{'type':'integer','enum':numeric}, {'type':'string','enum':[str(v) for v in numeric]}]
            for key in ['type', 'enum', 'minimum', 'maximum', 'description']:
                if key in schema: entry[key] = copy.deepcopy(schema[key])
            if 'default' in schema: detail['documentedDefault'] = schema.pop('default')
            detail.update(schema)
        if field in ['model', 'client_request_id']:
            entry['required'] = False
            detail['serverGenerated'] = True
            membership['systemGenerated'] = True
        mapping[field] = field
    modes = {'text_image' if kind == 'image' else 'text_video': {'required': []}}
    first = bool(set(fields) & {'start_image_url','first_frame','first_last_frame'}) or codec.get('nativeH3', False) or codec.get('referenceRole')=='first_frame'
    last = bool(set(fields) & {'end_image_url','last_frame','first_last_frame'})
    if 'image_url' in fields and '首帧' in fields['image_url'].get('description',''): first = True
    if (codec.get('framesInImages') or codec.get('frameEncoding') or 'first_last_frame' in fields) and 'images' in parameters:
        first = True; last = True
        if 'images' in parameters: parameters['images']['definition']['x-channel-parameter']['capabilities'] += ['first_frame','frames']
        if codec.get('frameEncoding'): parameters['images']['definition']['x-channel-parameter']['frameEncoding']=copy.deepcopy(codec['frameEncoding'])
    caps = {c for p in parameters.values() for c in p['definition']['x-channel-parameter']['capabilities']}
    for mode in ['edit_image'] if kind == 'image' else ['image_video', 'frames', 'video_ref', 'audio_ref', 'mixed_ref']:
        if mode in caps: modes[mode] = {'required': []}
    if first or last: modes['frames']={'required':[]}
    if submit.endswith('/edits'):
        modes.pop('text_image', None)
        modes['edit_image']={'required':['images']}
        if 'images' in parameters: parameters['images']['definition']['x-channel-parameter']['requiredIn']=['edit_image']
    for mode in modes:
        modes[mode]['required'] = [field for field, parameter in parameters.items() if mode in parameter['definition']['x-channel-parameter']['requiredIn']]
    if kind=='video' and any(parameters.get(field,{}).get('required') for field in ['images','videos','audios']): modes.pop('text_video',None)
    return identifier, {'id': identifier, 'title': title, 'kind': kind, 'method': 'POST', 'path': submit, 'status': 'documented-interface-not-account-verification', 'parameters': parameters, 'mapping': mapping, 'modes': modes, 'source': source, 'capabilities': {'firstFrame': bool(first), 'lastFrame': bool(last), 'multipleReferences': bool(caps - {'base'})}, 'codec': {'submit': submit, 'query': query, 'kind': kind, 'billing': 'unconfirmed', 'documentInterface': True, 'wire': wire, **codec}}


def restricted_rule(entry, changes):
    raw = {name: {**copy.deepcopy(rule['schema']), 'required':rule['required']} for name,rule in entry['codec']['wire'].items()}
    for field, rule in changes.items(): raw.setdefault(field, {}).update(rule)
    codec = {k:copy.deepcopy(v) for k,v in entry['codec'].items() if k not in ['wire','modelRules','documentInterface','kind','query','submit','billing']}
    _, result = contract(entry['title'], entry['kind'], entry['path'], entry['codec']['query'], raw, entry['source'], **codec)
    return {k:result[k] for k in ['parameters','mapping','modes','capabilities','codec']}


def attach_interfaces(providers):
    for data in providers.values(): data['interfaces'] = {}; data['version'] = '2.1.1'
    def add(provider, *args, **kwargs):
        key, value = contract(*args, **kwargs)
        providers[provider]['interfaces'][key] = value
        return value
    # Apifox request schemas/descriptions define independent endpoint contracts.
    for url, document in OPENAPI.items():
        if 'y5dprsil1i' not in url: continue
        provider = 'paisio_media'
        _, source = evidence(url)
        for path, methods in document.get('paths', {}).items():
            op = methods.get('post')
            if not op or ':generateContent' in path: continue  # separate existing Gemini codec below
            schema = {}
            for content in op.get('requestBody', {}).get('content', {}).values():
                candidate = resolve(content.get('schema', {}), document)
                if candidate.get('properties'): schema = candidate; break
            fields = {k: {**resolve(v, document), 'required': k in schema.get('required', [])} for k, v in schema.get('properties', {}).items()}
            for name, rule in markdown_parameters(op.get('description', '')).items(): fields[name] = {**fields.get(name, {}), **rule}
            kind = 'image' if ('images/' in path or any(s in op.get('summary', '') for s in ['香蕉', 'image'])) else 'video'
            if provider == 'paisio_media' and '475784237' in url:
                # The endpoint's prose explicitly documents these fields. quality
                # is restricted to the two named models, not an image baseline.
                fields = {'model': {'type': 'string', 'required': True}, 'prompt': {'type': 'string', 'required': True}, 'image': {'anyOf': [{'type': 'string'}, {'type': 'array', 'items': {'type': 'string'}}], 'required': False}, 'imageSize': {'type': 'string', 'enum': ['1K', '2K', '4K'], 'required': False}, 'aspectRatio': {'type': 'string', 'enum': ['1:1', '16:9', '9:16', '4:3', '3:4', '3:2', '2:3', '21:9', '9:21'], 'required': False}, 'size': {'type': 'string', 'required': False}, 'async': {'type': 'boolean', 'required': False}, 'n': {'type': 'integer', 'required': False}}
            if not fields: continue
            query = '/v1/images/generations/' if kind == 'image' and provider == 'paisio_media' else path.rstrip('/') + '/'
            if path.endswith('/edits'): query = '/v1/images/generations/'
            if provider == 'paisio_media' and '483061436' in url:
                fields['aspect_ratio']['enum'] = ['16:9', '9:16', '1:1', '21:9', '3:4', '4:3']
                fields['prompt']['maxLength'] = 2500
                for f, n in [('extra_images', 9), ('extra_videos', 3), ('extra_audios', 3)]: fields[f]['maxItems'] = n
            entry = add(provider, op.get('summary', path), kind, path, query, fields, source, mainImage=kind == 'video', framesInImages=False, uploadFields=['input_reference'] if 'input_reference' in op.get('description', '') else [])
            entry['modelRules'] = {}
            if provider=='paisio_media' and '475784237' in url:
                for name in ['gpt-image2.5-flare','gpt-image2.5-sunburst']:
                    entry['modelRules'][name] = restricted_rule(entry, {'quality':{'type':'string','enum':['low','medium','high','xhigh','max','auto'],'default':'auto','required':False}})
            if provider=='paisio_media' and '483061436' in url:
                for name in ['sd2-fast-pro','sd2-pro']: entry['modelRules'][name] = restricted_rule(entry, {'duration':{'enum':[10,15]}})
                entry['modelRules']['grok-imagine-video-1.5'] = restricted_rule(entry, {'duration':{'minimum':1,'maximum':15},'image_url':{'required':True}})
                entry['modelRules']['grok-imagine-video-1.5']['parameters']['images']['definition']['maxItems']=1
                entry['modelRules']['grok-imagine-video-1.5-fast'] = restricted_rule(entry, {'duration':{'enum':[6,10]}})
                entry['modelRules']['grok-imagine-video-1.5-fast']['parameters']['images']['definition']['maxItems']=7
            if entry['modelRules']: entry['codec']['modelRules']=entry['modelRules']
    from xcm_contracts import documented_xcm_video
    xcm = documented_xcm_video(providers['xcmapi_media'], contract)
    _, source = evidence('https://xcmapi.org/docs/QuickStart.html')
    schema = json.loads((ROOT / 'evidence/native-h3-reviewed-schema.json').read_text(encoding='utf8'))['schema']
    fields = {k: {**v, 'required': k in schema['required']} for k, v in schema['properties'].items()}
    native = add('xcmapi_media', '原生视频 JSON 接口（QuickStart）', 'video', '/v1/videos/generations', '/v1/videos/', fields, source, nativeH3=True, voicePresets=True, voiceChoices=['eve', 'leo'])
    # Same endpoint, documented model-specific wire shape; preserve saved IDs.
    native['modelRules'] = copy.deepcopy(xcm['modelRules'])
    native['sourceConflicts'] = copy.deepcopy(xcm['sourceConflicts'])
    native['sourceResolutions'] = copy.deepcopy(xcm['sourceResolutions'])
    # ArtBox prose, including the text/video/audio reference section, is the
    # source. Recommendations are not promoted to absolute request ceilings.
    raw, source = evidence('https://artbox.top/docs')
    fields = {k: {'type': 'string', 'required': True} for k in ['model', 'prompt', 'seconds']}
    for k in ['image_urls', 'video_urls', 'audio_urls']:
        assert k in raw; fields[k] = {'type': 'array', 'items': {'type': 'string'}, 'required': False}
    for k in ['start_image_url', 'end_image_url']:
        assert k in raw; fields[k] = {'type': 'string', 'required': False}
    assert 'generate_audio' in raw
    fields['generate_audio'] = {'type':'boolean','required':False,'description':'Only the documented 2.5 family supports native generated audio; verify other models manually'}
    for field in ['video_urls','audio_urls']: fields[field]['maxItems']=3
    add('artbox_media', '视频生成接口', 'video', '/v1/video/generations', '/v1/video/generations/', fields, source)
    return providers
