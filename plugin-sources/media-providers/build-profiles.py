"""Build endpoint contracts; frozen legacy profiles only preserve old execution.

New parameter initialization never enumerates documentation model examples.
"""
from pathlib import Path
import hashlib
import json
import sys
from interface_contracts import attach_interfaces

root = Path(__file__).resolve().parent
selected = next((arg.split('=',1)[1] for arg in sys.argv if arg.startswith('--provider=')), None)
if selected == 'xcmapi_media':
    # Updating one supplier's documents must not replay frozen legacy imports.
    from interface_contracts import contract
    from xcm_contracts import documented_xcm_video
    providers = json.loads((root/'profiles.json').read_text(encoding='utf8'))
    entry = documented_xcm_video(providers[selected], contract)
    native = providers[selected]['interfaces']['interface:0d35f19e841e7b7f']
    native['modelRules'] = entry['modelRules']
    native['codec'].pop('modelRules', None)
    native['sourceConflicts'] = entry['sourceConflicts']
    native['sourceResolutions'] = entry['sourceResolutions']
else:
    if selected:
        raise ValueError('Unknown provider for incremental refresh: ' + selected)
    raw = (root / 'legacy-profiles.json').read_bytes()
    # The frozen source was hashed with CRLF before the JSON checkout switched to LF.
    original = raw.replace(b'\r\n', b'\n').replace(b'\n', b'\r\n')
    assert hashlib.sha256(original).hexdigest() == '5d886ba687a54c3032ee88830b177968888287d3f59ed2f9e6aa0ec1bc862a11'
    legacy = json.loads(raw)
    providers = attach_interfaces({key: legacy[key] for key in ('paisio_media','xcmapi_media','artbox_media')})
(root / 'profiles.json').write_text(json.dumps(providers, ensure_ascii=False, indent=2) + '\n', encoding='utf8', newline='\n')
lock = json.loads((root / 'sources.lock.json').read_text(encoding='utf8'))
lock['interfaceParameters'] = {'format': 'plugin-interface-contract/v1', 'legacyExecutionSHA256': '5d886ba687a54c3032ee88830b177968888287d3f59ed2f9e6aa0ec1bc862a11', 'builderSHA256': hashlib.sha256((root / 'interface_contracts.py').read_bytes()).hexdigest(), 'documentIndexSHA256': hashlib.sha256((root / 'evidence/parameters-20261017/index.json').read_bytes()).hexdigest(), 'modelExamplesCreateBindings': False}
lock['xcmVideoParameters'] = {'extractorSHA256':hashlib.sha256((root/'xcm_contracts.py').read_bytes()).hexdigest(),'sources':json.loads((root/'evidence/xcm-video-20261024/sources.json').read_text(encoding='utf8')),'modelsCreateBindings':False,'pricesChanged':False}
(root / 'sources.lock.json').write_text(json.dumps(lock, ensure_ascii=False, indent=2) + '\n', encoding='utf8', newline='\n')
print(json.dumps({key: {'interfaces': len(value['interfaces']), 'legacyExecutionModels': len(value['models'])} for key, value in providers.items()}))
