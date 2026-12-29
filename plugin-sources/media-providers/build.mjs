import fs from 'node:fs';
import path from 'node:path';
import {fileURLToPath} from 'node:url';
import {digest, json, providerBuild} from '../provider-build.mjs';
import { paisioArkContract, paisioArkEvidencePath, paisioArkVersion } from './paisio-ark-contract.mjs';
const root=path.dirname(fileURLToPath(import.meta.url));
const expected=['paisio_media','yuxibox_media','xcmapi_media','artbox_media','lxmone_media','zhangyuge_media'];
const profiles=JSON.parse(fs.readFileSync(path.join(root,'profiles.json'),'utf8'));
if(JSON.stringify(Object.keys(profiles).sort())!==JSON.stringify([...expected].sort()))throw new Error('Exactly six providers are required');
const pluginVersion='2.1.5';
const versions = {paisio_media:paisioArkVersion, xcmapi_media:'2.1.7'};
const localized = (en, zh) => ({en, 'zh-CN':zh});
const quantity = (unit, en, zh) => ({type:'number',unit,description:localized(en,zh)});
function schemaFor(p, configurable) {
  const schema = {};
  if (p.billing === 'unconfirmed' || p.billing === 'request_count') schema.request_count = p.kind === 'video' ? quantity('count','Video request unit price','视频请求单价') : quantity('count','Image request unit price','图片请求单价');
  if (p.billing === 'image_count' || (p.billing === 'unconfirmed' && p.kind === 'image')) schema.image_count = quantity('count','Image generation unit price','图片生成单价');
  if (p.billing === 'seconds' || (p.billing === 'unconfirmed' && p.kind === 'video' && (p.secondsField || p.fixedSeconds))) schema.seconds = quantity('second','Video generation unit price','视频生成单价');
  if (!configurable && p.kind === 'video' && p.resolutions?.length > 1) {
    schema.resolution = {enum:p.resolutions.map(v => v.toLowerCase()),description:localized('Output video resolution','输出视频分辨率')};
  }
  if (configurable && p.kind === 'video') schema.resolution = {enum:[...new Set([...(p.resolutions || []).map(v => v.toLowerCase()), '480p', '720p', '1080p'])],description:localized('Output video resolution','输出视频分辨率')};
  if (p.billImageSize) schema.image_size = {enum:p.imageSizes || [...new Set(Object.values(p.sizeTiers))],description:localized('Image resolution','图片分辨率')};
  if (p.qualityTier) schema.quality_tier = {enum:['standard','enhanced'],description:localized('Image quality','图片画质'),enumLabels:{standard:localized('Standard','标准'),enhanced:localized('Enhanced','增强')}};
  if (p.audio) {
    // Keep the original display label in immutable, published interface plugins.
    const description = configurable
      ? localized('Generate audio','生成音频')
      : localized('Whether audio is generated','是否生成音频');
    schema.generate_audio = {type:'boolean',description};
  }
  return schema;
}
function exampleFor(p, schema) {
  const facts = {};
  for (const [field, value] of Object.entries(schema)) {
    facts[field] = value.enum ? value.enum[0] : value.type === 'boolean' ? (p.audioDefault || false) : field === 'seconds' ? p.defaultSeconds || p.secondsChoices?.[0] || p.minSeconds : 1;
  }
  return facts;
}
export function metadata(provider) {
  const models = Object.keys(provider.models).filter(name=>!provider.models[name].compatibilityAlias);
  const protocols = [], routes = [];
  for (const kind of ['image','video']) {
    const names = models.filter(n => provider.models[n].kind === kind);
    if (!names.length) continue;
    protocols.push({name:'openai_' + kind,models:names});
    for (const tail of kind === 'image' ? ['images/generations','images/edits'] : ['videos']) routes.push({method:'POST',path:'/' + provider.key + '/v1/' + tail,type:'submit',decode:'submit',render:'render',models:names});
  }
  routes.push({method:'GET',path:'/' + provider.key + '/v1/tasks/:task_id',type:'query',render:'render'});
  const description = protocols.length > 1 ? localized('Image and video task integration','图片与视频任务接入') : localized('Video task integration','视频任务接入');
  const meta = {apiVersion:1,key:provider.key,name:provider.name,version:provider.interfaces ? (versions[provider.key] ?? pluginVersion) : provider.version,author:{name:'juhefuwu'},description,website:provider.website,models,fetchMode:'per_task',protocols,routes,usageProfiles:models.map(model => {
    const p = provider.models[model], schema = schemaFor(p, !!provider.interfaces);
    return {models:[model],schema,examples:[{label:'Standard request',facts:exampleFor(p,schema)}]};
  })};
  if (provider.baseUrl) meta.baseUrl = provider.baseUrl;
  if (provider.modelDiscovery) meta.modelDiscovery = provider.modelDiscovery;
  if (!provider.interfaces) return meta;
  meta.parameterInterfaces = Object.fromEntries(Object.entries(provider.interfaces).map(([key,value]) => {
    const {codec,...contract}=value;
    if (contract.modelRules) contract.modelRules = Object.fromEntries(Object.entries(contract.modelRules).map(([model, rule]) => { const {codec,...definition}=rule; return [model,definition]; }));
    return [key,contract];
  }));
  return meta;
}

const {read, emit} = providerBuild(import.meta.url);
const runtime=read('runtime.js')+'\n'+read('interface-runtime.js');
// Compile Ark hooks only into Paisio. Shared source and unrelated immutable
// plugin artifacts keep their existing execution and reproducible hashes.
const paisioRuntimeExtensions = [
  [
    "function normalize(ctx) {\n  const p = profile(ctx), body = ctx.requestBody || {}; let input = body.input;\n  if (!object(input)) fail('normalized request is missing');\n  if (p.documentInterface) return normalizeDocumentInterface(ctx, p, body);\n  if (PROVIDER.key === 'xcmapi_media' && p.kind === 'video' && own(input, 'client_request_id')) {\n    input = copy(input); delete input.client_request_id;\n",
    "function normalize(ctx) {\n  const p = profile(ctx), body = ctx.requestBody || {}; let input = body.input;\n  if (!object(input)) fail('normalized request is missing');\n  if (p.paisioArk) return normalizePaisioArk(ctx, p, body);\n  if (PROVIDER.models[ctx.upstreamModel || ctx.model]?.paisioArk) fail('this model requires the Paisio Seedance Ark protocol');\n  if (p.documentInterface) return normalizeDocumentInterface(ctx, p, body);\n  if (PROVIDER.key === 'xcmapi_media' && p.kind === 'video' && own(input, 'client_request_id')) {\n    input = copy(input); delete input.client_request_id;\n"
  ],
  [
    "export function buildSubmitRequest(ctx) {\n  if (ctx.upstream && ctx.upstream.kind !== 'vendor') fail('this plugin connects directly to the vendor');\n  const r = normalize(ctx);\n  if (r.p.documentInterface) return documentInterfaceRequest(ctx, r);\n  if (r.p.kind === 'image') return imageRequest(ctx, r);\n  const body = videoBody(r);\n",
    "export function buildSubmitRequest(ctx) {\n  if (ctx.upstream && ctx.upstream.kind !== 'vendor') fail('this plugin connects directly to the vendor');\n  const r = normalize(ctx);\n  if (r.p.paisioArk) return paisioArkRequest(ctx, r.p.submit, r.outbound);\n  if (r.p.documentInterface) return documentInterfaceRequest(ctx, r);\n  if (r.p.kind === 'image') return imageRequest(ctx, r);\n  const body = videoBody(r);\n"
  ],
  [
    "function videoURL(raw) {\n  if (PROVIDER.outputURLPending) return '';\n  const body = unwrap(raw);\n  let candidates = [];\n  if (PROVIDER.key === 'cangyuan_media') candidates = [body.video_url, Array.isArray(body.data) && (body.data[0] || {}).url];\n  else if (PROVIDER.key === 'lxmone_media') candidates = [(body.metadata || {}).direct_url, body.video_url, body.url];\n",
    "function videoURL(raw) {\n  if (PROVIDER.outputURLPending) return '';\n  const body = unwrap(raw);\n  if (PROVIDER.models[body.model]?.paisioArk) return paisioArkResultURL(body, 'video_url');\n  let candidates = [];\n  if (PROVIDER.key === 'cangyuan_media') candidates = [body.video_url, Array.isArray(body.data) && (body.data[0] || {}).url];\n  else if (PROVIDER.key === 'lxmone_media') candidates = [(body.metadata || {}).direct_url, body.video_url, body.url];\n"
  ],
  [
    "}\nfunction taskResult(ctx, raw) {\n  const p = profile(ctx), body = unwrap(raw), status = text(body.status).toLowerCase();\n  if (['failed','error','expired','cancelled','canceled'].includes(status)) return {status:'FAILURE',progress:'100%',reason:failureReason(body)};\n  if (['completed','succeeded','success','done'].includes(status)) {\n    const url = p.kind === 'video' ? videoURL(body) : '';\n",
    "}\nfunction taskResult(ctx, raw) {\n  const p = profile(ctx), body = unwrap(raw), status = text(body.status).toLowerCase();\n  if (p.paisioArk) return paisioArkStatus(ctx, raw);\n  if (['failed','error','expired','cancelled','canceled'].includes(status)) return {status:'FAILURE',progress:'100%',reason:failureReason(body)};\n  if (['completed','succeeded','success','done'].includes(status)) {\n    const url = p.kind === 'video' ? videoURL(body) : '';\n"
  ],
  [
    "  if (response.statusCode < 200 || response.statusCode >= 300) throw new Error('upstream_submit_http_' + response.statusCode);\n  if (!object(body)) throw new Error('upstream_submit_failed');\n  const state = {protocolTemplate:(ctx.requestBody || {}).protocolTemplate,pluginVersion:meta.version,configurationRevision:ctx.configurationRevision||0,operation:r.operation,query:r.operation === 'image_edit' ? r.p.editQuery || r.p.query : r.p.query};\n  const id = data.task_id || data.id || data.request_id;\n  const result = taskResult(ctx, body);\n  // A terminal task can carry error details or stale outputs. Respect its status\n",
    "  if (response.statusCode < 200 || response.statusCode >= 300) throw new Error('upstream_submit_http_' + response.statusCode);\n  if (!object(body)) throw new Error('upstream_submit_failed');\n  const state = {protocolTemplate:(ctx.requestBody || {}).protocolTemplate,pluginVersion:meta.version,configurationRevision:ctx.configurationRevision||0,operation:r.operation,query:r.operation === 'image_edit' ? r.p.editQuery || r.p.query : r.p.query};\n  if (r.p.paisioArk) {\n    if (body.error) return {taskId:ctx.publicTaskId || utils.uuid(), taskData:body, state, immediate:{status:'FAILURE', progress:'100%', reason:failureReason(body)}};\n    return {taskId:taskID(body.id), taskData:body, state};\n  }\n  const id = data.task_id || data.id || data.request_id;\n  const result = taskResult(ctx, body);\n  // A terminal task can carry error details or stale outputs. Respect its status\n"
  ],
  [
    "  const path=(ctx.state||{}).query||expected;\n  if(path!==expected)throw new Error('pinned query contract does not match this plugin version');\n  if (!path) throw new Error('task cannot be polled');\n  return request(ctx, path + encodeURIComponent(taskID(ctx.taskId)));\n}\nexport function parseTaskResult(ctx, body) { return taskResult(ctx, body); }\nexport function extractUsage(ctx) {\n  const r = normalize(ctx), p = r.p;\n  const facts = {};\n  if (p.billing === 'unconfirmed') {\n    facts.request_count = 1;\n",
    "  const path=(ctx.state||{}).query||expected;\n  if(path!==expected)throw new Error('pinned query contract does not match this plugin version');\n  if (!path) throw new Error('task cannot be polled');\n  const target = path + encodeURIComponent(taskID(ctx.taskId));\n  return p.paisioArk ? paisioArkRequest(ctx, target) : request(ctx, target);\n}\nexport function parseTaskResult(ctx, body) { return taskResult(ctx, body); }\nexport function extractUsage(ctx) {\n  const r = normalize(ctx), p = r.p;\n  if (p.paisioArk) return paisioArkUsage(ctx, r);\n  const facts = {};\n  if (p.billing === 'unconfirmed') {\n    facts.request_count = 1;\n"
  ],
  [
    "export function extractUsageOnComplete(ctx, result, body) {\n  if (result.status !== 'SUCCESS') return {};\n  const p = profile(ctx);\n  if (p.kind === 'image') {\n    const count = imageCount(body);\n    // Missing or absurd output counts must not decrease a frozen reservation.\n",
    "export function extractUsageOnComplete(ctx, result, body) {\n  if (result.status !== 'SUCCESS') return {};\n  const p = profile(ctx);\n  if (p.paisioArk) return paisioArkCompletionUsage(body);\n  if (p.kind === 'image') {\n    const count = imageCount(body);\n    // Missing or absurd output counts must not decrease a frozen reservation.\n"
  ],
  [
    "}\nexport function listArtifacts(task) {\n  if (task.status !== 'SUCCESS') return [];\n  if (String(task.action).startsWith('image_')) return imageEntries(task.data).filter(item => item.url).map((_, i) => ({key:'image-' + (i + 1),type:'image'}));\n  return videoURL(task.data) || PROVIDER.content ? [{key:'video',type:'video',mimeType:'video/mp4'}] : [];\n}\nexport function buildContentRequest(ctx) {\n  const method = ctx.clientRequest && ctx.clientRequest.method === 'HEAD' ? 'HEAD' : 'GET';\n  // Prefer Paisio's public result URL without forwarding channel credentials.\n  // Its authenticated content endpoint redirects to a different CDN origin.\n  if (PROVIDER.key === 'paisio_media' && ctx.artifactKey === 'video') {\n",
    "}\nexport function listArtifacts(task) {\n  if (task.status !== 'SUCCESS') return [];\n  if (PROVIDER.models[task.data?.model]?.paisioArk) return paisioArkArtifacts(task.data);\n  if (String(task.action).startsWith('image_')) return imageEntries(task.data).filter(item => item.url).map((_, i) => ({key:'image-' + (i + 1),type:'image'}));\n  return videoURL(task.data) || PROVIDER.content ? [{key:'video',type:'video',mimeType:'video/mp4'}] : [];\n}\nexport function buildContentRequest(ctx) {\n  const method = ctx.clientRequest && ctx.clientRequest.method === 'HEAD' ? 'HEAD' : 'GET';\n  if (PROVIDER.models[ctx.data?.model]?.paisioArk) {\n    if (!['video','last_frame'].includes(ctx.artifactKey)) throw new Error('artifact_not_found');\n    const url = paisioArkResultURL(ctx.data, ctx.artifactKey === 'video' ? 'video_url' : 'last_frame_url');\n    if (!url) throw new Error('artifact_not_found');\n    return {url, method, credentialless:true};\n  }\n  // Prefer Paisio's public result URL without forwarding channel credentials.\n  // Its authenticated content endpoint redirects to a different CDN origin.\n  if (PROVIDER.key === 'paisio_media' && ctx.artifactKey === 'video') {\n"
  ]
];
const ark = paisioArkContract(digest);
const published = JSON.parse(read('published.json'));
const inputs=Object.fromEntries(['published.json','profiles.json','yuxibox-runtime.js','runtime.js','interface-runtime.js','interface_contracts.py','xcm_contracts.py','xcm-runtime.js','sources.lock.json','build.mjs','paisio-ark-contract.mjs','paisio-ark.js',paisioArkEvidencePath].map(name=>[name,digest(read(name))]));
const manifest={format:'six-provider-plugin-build/v2',version:pluginVersion,status:'candidate-not-installed',preserveKeys:true,inputs,plugins:[]};
const only=process.argv.find(arg=>arg.startsWith('--provider='))?.split('=')[1];
// Explicit model lists use the same runtime, without registering a channel
// configuration template or joining the six-channel initialization plan.
const fixedProviders = {
  cangyuan_media: '../cangyuan-media',
  newapi_video_generations: '../newapi-video-generations',
};
function argument(name) {
  const i = process.argv.indexOf(name);
  if (i < 0) return;
  if (!process.argv[i+1] || process.argv[i+1].startsWith('--')) throw new Error('Missing value for '+name);
  return path.resolve(process.argv[i+1]);
}

function buildFixedModels(key, profileFile, lockFile, out) {
  const source = fs.readFileSync(profileFile,'utf8').replace(/\r\n/g,'\n');
  const lock = fs.readFileSync(lockFile,'utf8').replace(/\r\n/g,'\n');
  const entries = JSON.parse(source);
  const provider = entries[key];
  if (Object.keys(entries).length !== 1 || provider?.key !== key || !provider.version || provider.interfaces) {
    throw new Error('Expected one versioned model list for '+key);
  }
  const meta = metadata(provider);
  const evidence = JSON.parse(lock).review20261015;
  const inputs = {
    'build.mjs': digest(read('build.mjs')),
    'profiles.json': digest(source),
    'runtime.js': digest(read('runtime.js')),
    'sources.lock.json': digest(lock),
  };
  // Fixed models keep the original error contract. Cangyuan requires
  // asynchronous image generation and editing even without a client flag.
  let driver = read('runtime.js').replace('model needs interface settings before it can run:', 'model is not in the reviewed catalog:');
  if (key === 'cangyuan_media') {
    const hook = "  if (r['async']!==undefined) body['async']=r['async'];";
    if (driver.split(hook).length !== 2) throw new Error('Cangyuan image transport hook missing');
    driver = driver.replace(hook, "  if (p.imageMode === 'cangyuan') body['async'] = true;");
  }
  const docs = evidence.publicSources.filter(s => new URL(s.url).hostname === new URL(provider.website).hostname);
  const compiled = '// Generated by media-providers/build.mjs from reviewed model profiles.\n' +
    '// Source lock SHA256: '+inputs['sources.lock.json']+'\n' +
    docs.map(s=>'// Documentation: '+s.url+' SHA256 '+s.sha256+'\n').join('') +
    'const PROVIDER = '+JSON.stringify(provider,null,2)+';\nexport const meta = '+JSON.stringify(meta,null,2)+';\n'+driver;
  const file = key+'.plugin.js';
  const entry = {key, version:meta.version, file, models:meta.models.length, sha256:digest(compiled), modelDiscovery:!!meta.modelDiscovery};
  const manifest = {hostBaseCommit:evidence.hostBaseCommit, reviewedOn:'2026-10-15', status:'candidate-not-installed', inputs, plugins:[entry]};
  const target = path.relative(root,out).split(path.sep).join('/');
  emit({[target+'/'+file]:compiled, [target+'/manifest.json']:json(manifest)});
}

const customProfiles = argument('--profiles');
const customLock = argument('--source-lock');
const customOut = argument('--out');
if (customProfiles || customLock || customOut) {
  if (!customProfiles || !customLock || !customOut || only) throw new Error('Use --profiles, --source-lock and --out together');
  const [key] = Object.keys(JSON.parse(fs.readFileSync(customProfiles,'utf8')));
  if (!Object.hasOwn(fixedProviders,key)) throw new Error('Unknown fixed-model provider');
  buildFixedModels(key, customProfiles, customLock, customOut);
} else {
  if (only && !Object.hasOwn(fixedProviders,only) && !expected.includes(only)) throw new Error('Unknown provider');
  for (const [key, dir] of Object.entries(fixedProviders)) {
    if (only && key !== only) continue;
    const base = path.resolve(root,dir);
    buildFixedModels(key, path.join(base,'profiles.json'), path.join(base,'sources.lock.json'), path.join(base,'dist'));
  }
  if (!only || expected.includes(only)) buildConfiguredProviders();
}

// The four 2.1.5 releases predate the XCM identity and Paisio CDN hooks.
// Restore only their original transport code when reproducing those exact
// versions. Any other change must pass the published SHA or use a new version.
function publishedTransport(source) {
  return source
    .replace(/  if \(body !== undefined\) \{\n    if \(PROVIDER.key === 'xcmapi_media'[\s\S]*?result.body = body;\n  \}/,
      "  if (body !== undefined) { result.headers['Content-Type'] = 'application/json'; result.body = body; }")
    .replace(/  if \(PROVIDER.key === 'xcmapi_media' && p.kind === 'video' && own\(input, 'client_request_id'\)\) \{[^}]+\}\n/, '')
    .replace('  const descriptor = request(ctx, r.p.submit, body);', `  if (r.p.clientRequestId === 'publicTaskId') {
    // Only reviewed supplier profiles opt in. Reuse the gateway task identity
    // across retries; generating a fresh value could create a second paid task.
    if (typeof ctx.publicTaskId !== 'string' || !/^[A-Za-z0-9_.:-]{16,128}$/.test(ctx.publicTaskId)) fail('a valid stable gateway task id is required');
    body.client_request_id = ctx.publicTaskId;
  }
  const descriptor = request(ctx, r.p.submit, body);`)
    .replace(/  \/\/ Prefer Paisio's public result URL[^}]+\};\n  \}\n/, '')
    .replace(/^  if \(PROVIDER.key === 'xcmapi_media' && p.kind === 'video'\) delete input.client_request_id;\n/m, '')
    .replace(/^  if \(PROVIDER.key==='xcmapi_media' && p.xcmReferenceRules\) prepareXcmReferences\(input,p\);\n/m, '');
}

function buildConfiguredProviders() {
  const artifacts = {};
  for(const previous of Object.values(profiles)){
   const paisio = previous.key === 'paisio_media';
   if (paisio && (Object.hasOwn(previous.interfaces, ark.id) || Object.keys(ark.providerModels).some(model => Object.hasOwn(previous.models, model)))) {
     throw new Error('Paisio Ark conflicts with an existing model or interface');
   }
   const provider = paisio ? {
     ...previous, models:{...previous.models,...ark.providerModels}, interfaces:{...previous.interfaces,[ark.id]:ark.interface},
   } : previous;
   let providerRuntime = runtime;
   if (paisio) for (const [before, after] of paisioRuntimeExtensions) {
     if (providerRuntime.split(before).length !== 2) throw new Error('Paisio Ark runtime extension no longer matches shared source');
     providerRuntime = providerRuntime.replace(before, after);
   }
   const meta=metadata(provider);
   if(paisio) {
     for (const profile of meta.usageProfiles) {
       const model = ark.runtime.models[profile.models[0]];
       if (!model) continue;
       profile.schema = {
         tokens: quantity('token', 'Video generation token unit price', '视频生成 Token 单价'),
         resolution: {enum:model.resolutions, description:localized('Output video resolution','输出视频分辨率')},
         has_reference_video: {type:'boolean', description:localized('Reference video present','存在参考视频')},
       };
       const {pixels, framesPerSecond, divisor} = ark.runtime.estimate;
       const [width, height] = pixels['720p'];
       profile.examples = [{
         label:'720p · 5s', facts:{tokens:Math.ceil(width * height * framesPerSecond * 5 / divisor), resolution:'720p', has_reference_video:false},
       }];
     }
     if (!only || only === previous.key) artifacts['../../pkg/modelconfig/paisio_ark.catalog.json'] = json(ark.catalog);
   }
   // Native edit routes claim only exact models whose source declares edits.
   for(const route of meta.routes){
     if(route.path.endsWith('/images/edits'))route.models=route.models.filter(name=>!!provider.models[name].edit);
     if(paisio && route.path.endsWith('/v1/videos'))route.models=route.models.filter(name=>!provider.models[name].paisioArk);
   }
   const release = published[provider.key];
   const pinned = release?.version === meta.version;
   if (pinned && meta.version === '2.1.5') providerRuntime = publishedTransport(providerRuntime);
   const source='// Generated six-provider v2 candidate. Do not edit this file.\n'+
    '// Source-backed definitions; not installed or account-verified.\n'+
    '// Profiles SHA256 '+(pinned ? release.profiles : inputs['profiles.json'])+'; source lock SHA256 '+(pinned ? release.sources : inputs['sources.lock.json'])+'\n'+
    'const PROVIDER = '+JSON.stringify(provider,null,2)+';\nexport const meta = '+JSON.stringify(meta,null,2)+';\n'+providerRuntime+(provider.key==='yuxibox_media'?'\n'+fs.readFileSync(path.join(root,'yuxibox-runtime.js'),'utf8'):'')+(provider.key==='xcmapi_media'?'\n'+fs.readFileSync(path.join(root,'xcm-runtime.js'),'utf8'):'')+
    (paisio?'\nconst PAISIO_ARK = '+JSON.stringify(ark.runtime)+';\n'+fs.readFileSync(path.join(root,'paisio-ark.js'),'utf8'):'');
   // Match the dashboard source editor's canonical line endings for immutable uploads.
   const installedSource=paisio || provider.key==='xcmapi_media'?source.replace(/\r\n/g,'\n'):source;
   if (pinned && digest(installedSource) !== release.sha256) throw new Error(provider.key+'@'+meta.version+' differs from the published source; bump its version before rebuilding');
   const file=provider.key+'.plugin.js';
   if (only && only !== provider.key) {
     if (read('dist/'+file)!==installedSource) throw new Error('Unselected artifact changed: '+file+'. Rebuild the full set.');
   } else artifacts['dist/'+file] = installedSource;
   manifest.plugins.push({key:provider.key,version:meta.version,file,models:meta.models.length,pendingModels:Object.keys(provider.pendingModels).length,sha256:digest(installedSource)});
  }
  emit({...artifacts, 'dist/manifest.json': json(manifest)});
  console.log(JSON.stringify({status:manifest.status,plugins:manifest.plugins.map(({key,models,pendingModels})=>({key,models,pendingModels}))}));
}
