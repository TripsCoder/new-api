import fs from 'node:fs';
import crypto from 'node:crypto';
import {officialContract} from './official-contract.mjs';

const root=new URL('./',import.meta.url);
// Hash and compile the same canonical text on Windows and Linux checkouts.
const read=name=>Buffer.from(fs.readFileSync(new URL(name,root),'utf8').replace(/\r\n/g,'\n'));
const digest=data=>crypto.createHash('sha256').update(data).digest('hex');
const check=process.argv.includes('--check');
const sources=['openapi','models'].map(name=>({file:'evidence/'+name+'.js.txt',url:'https://fenglang.cloud/js/'+name+'.js',sha256:digest(read('evidence/'+name+'.js.txt')),readAt:'2026-10-24',status:'public-documentation'}));
const source=sources[0];
const discoverySource={file:'evidence/discovery-20261102-models.js.txt',url:'https://fenglang.cloud/js/models.js',sha256:digest(read('evidence/discovery-20261102-models.js.txt')),readAt:'2026-11-02',status:'live-public-video-catalog'};
const resolutionSource={file:'evidence/models-20261221.js.txt',url:'https://fenglang.cloud/js/models.js',sha256:digest(read('evidence/models-20261221.js.txt')),readAt:'2026-12-21',status:'public-documentation-resolution-aliases'};
for(const model of ['seedance-2.6','seedance-2.6-flash']) if(!read(resolutionSource.file).toString().includes("['"+model+"',")) throw new Error('Missing reviewed resolution model '+model);
const officialSources=[['official.html','https://fenglang.cloud/docs/seedance-official.html'],['models.js','https://fenglang.cloud/js/models.js'],['openapi.js','https://fenglang.cloud/js/openapi.js']].map(([file,url])=>({file:'evidence/official-20261102-'+file+'.txt',url,sha256:digest(read('evidence/official-20261102-'+file+'.txt')),readAt:'2026-11-02',status:'public-documentation'}));
officialSources.push({file:'evidence/ark-create-20261102.md.txt',url:'https://ark.volcengine.com/region:cn-beijing/docs/create-video-generation-task-api.md',sha256:digest(read('evidence/ark-create-20261102.md.txt')),readAt:'2026-11-02',status:'official-protocol-reference'});
const corporateSource={file:'evidence/official-20261111-models.js.txt',url:'https://fenglang.cloud/js/models.js',sha256:digest(read('evidence/official-20261111-models.js.txt')),readAt:'2026-11-11',status:'public-documentation'};
const native26Sources={
  catalog:{file:'evidence/official-20261226-models.js.txt',url:'https://fenglang.cloud/js/models.js',sha256:digest(read('evidence/official-20261226-models.js.txt')),readAt:'2026-12-26',status:'public-documentation'},
  protocol:{file:'evidence/ark-create-20261226.md.txt',url:'https://ark.volcengine.com/region:cn-beijing/docs/create-video-generation-task-api.md',sha256:digest(read('evidence/ark-create-20261226.md.txt')),readAt:'2026-12-26',status:'official-protocol-reference'},
};
const official=officialContract(officialSources[0],digest,corporateSource,native26Sources);
for(const rule of Object.values(official.modelRules)) {
  if(rule.source!==native26Sources.catalog) rule.parameters.priority.source=officialSources[3];
}
for(const model of Object.keys(official.modelRules)) if(!read(model==='doubao-seedance-2-6-261215'?native26Sources.catalog.file:model.endsWith('-corp')?corporateSource.file:officialSources[1].file).toString().includes("['"+model+"',")) throw new Error('Missing reviewed official ID '+model);
for(const [model,rule] of Object.entries(official.modelRules)) if(model!=='doubao-seedance-2-6-261215') for(const field of ['images','videos','audios']) rule.parameters[field].source=model.endsWith('-corp')?corporateSource:officialSources[1];
officialSources.push(corporateSource);
officialSources.push(native26Sources.catalog,native26Sources.protocol);
const parameter=(type,vendorFields,capabilities,description,extra={})=>({type,required:false,description,source,definition:{type,description,'x-channel-parameter':{vendorFields,capabilities,requiredIn:[],status:'documented'},...extra}});
const refs=(field,capabilities)=>parameter('array',[field],capabilities,'公网 HTTPS 素材 URL 数组',{items:{type:'string',format:'uri'}});
const parameters={
  model:{...parameter('string',['model'],['base'],'账号实际可用模型'),required:true},
  prompt:{...parameter('string',['prompt'],['base'],'视频提示词',{minLength:1}),required:true},
  mode:parameter('string',['mode'],['base'],'上游生成模式',{enum:['t2v','i2v','firstlast','reference']}),
  seconds:{...parameter('integer',['seconds','duration'],['base'],'视频时长',{minimum:1,maximum:3600}),minimum:1,maximum:3600},
  resolution:parameter('string',['resolution'],['base'],'分辨率，按模型文档确认'),
  aspect_ratio:parameter('string',['aspect_ratio'],['base'],'画面比例'),
  generate_audio:parameter('boolean',['generate_audio'],['base'],'生成音频'),
  watermark:parameter('boolean',['watermark'],['base'],'添加水印'),
  seed:parameter('integer',['seed'],['base'],'随机种子',{minimum:-1,maximum:Number.MAX_SAFE_INTEGER}),
  output_format:parameter('string',['output_format'],['base'],'输出格式',{enum:['mp4','mov']}),
  start_image_url:parameter('string',['input_reference'],['image_video','frames'],'首帧 HTTPS URL',{format:'uri'}),
  end_image_url:parameter('string',['last_frame'],['frames'],'尾帧 HTTPS URL',{format:'uri'}),
  images:refs('reference_image_urls',['image_video','mixed_ref','video_ref','audio_ref']),
  videos:refs('reference_video_urls',['video_ref','mixed_ref']),
  audios:refs('reference_audio_urls',['audio_ref','mixed_ref']),
};
// Exact IDs below are present in the live public UI source, not inferred from
// display names and not claimed as authenticated /pricing discovery.
const documented=[
  ['seedance-2.6',4,30,['720p','1080p','4k'],[30,10,10]],
  ['seedance-2.6-flash',4,30,['720p','1080p'],[10,5,5]],
  ['seedance-2.5',4,30,['480p','720p','1080p'],[30,10,10]],
  ['seedance-2.0',4,15,['480p','720p','1080p'],[9,3,3]],
  ['seedance-2.0-fast',4,15,['480p','720p'],[9,3,3]],
  ['seedance-2.0-mini',4,15,['480p','720p'],[9,3,3]],
  ['minimax-video-h3',5,15,['768p','2k'],[9,0,0]],
];
const modelRules={};
for (const [model,min,max,resolutions,counts] of documented) {
  const modelSource = model === 'seedance-2.6' || model === 'seedance-2.6-flash' ? resolutionSource : sources[1];
  if (!read(modelSource.file).toString().includes("['"+model+"',")) throw new Error('Missing reviewed exact ID '+model);
  const values=structuredClone(parameters);
  for (const value of Object.values(values)) value.source = modelSource;
  values.seconds.minimum=min;values.seconds.maximum=max;
  Object.assign(values.seconds.definition,{minimum:min,maximum:max});
  values.resolution.enum=resolutions;values.resolution.definition.enum=resolutions;
  for (const [index,key] of ['images','videos','audios'].entries()) values[key].definition.maxItems=counts[index];
  const unsupportedFields=model==='minimax-video-h3'?['generate_audio','watermark','seed','output_format']:[];
  // Keep excluded request members visible in the documented rule for driver
  // rejection, but do not offer unsupported controls in the UI projection.
  for (const field of unsupportedFields) delete values[field];
  modelRules[model]={parameters:values,unsupportedFields,source:modelSource};
}
const id='interface:'+digest('fenglang_video:POST:/open/v1/videos').slice(0,16);
const contract={id,title:'风浪云创建视频任务',kind:'video',method:'POST',path:'/open/v1/videos',status:'documented-interface-not-account-verification',source,parameters,modelRules,
  mapping:Object.fromEntries(Object.keys(parameters).map(field=>[field,field])),
  modes:Object.fromEntries(['text_video','image_video','frames','video_ref','audio_ref','mixed_ref'].map(mode=>[mode,{required:[]}])),
  capabilities:{multipleReferences:true},
  pending:[
    'Authenticated /pricing response shape and account-visible model IDs remain unverified; discovery fails closed on other shapes',
    'Seedance 2.0 documentation says fixed 15 seconds while current public catalog and user specification say 4-15; no paid request verified',
    'Reference clip minimum 2 seconds and per-media-class aggregate 30 seconds require supplier media inspection; URL/count checks are local',
    'Aspect ratios, output formats and optional controls require actual model confirmation',
    'Per-second reservation requires explicit seconds or an administrator-saved duration default; no provider default is fabricated',
    'No actual output-duration usage is documented; completion retains reserved requested seconds',
  ]};
// The host validates exact-model documents independently of the common table.
// Each rule therefore carries the complete supported modes and field mapping.
for (const [model,rule] of Object.entries(modelRules)) {
  Object.assign(rule,{id,title:contract.title,kind:contract.kind,path:contract.path,method:contract.method,status:contract.status,
    mapping:Object.fromEntries(Object.keys(rule.parameters).map(field=>[field,field])),
    modes:Object.fromEntries(Object.entries(contract.modes).filter(([mode])=>model!=='minimax-video-h3' || !['video_ref','audio_ref','mixed_ref'].includes(mode))),
    capabilities:contract.capabilities});
}
// Usage labels describe pricing dimensions, not per-model request candidates.
// Each request still passes the exact modelRules above before usage extraction.
const usageSchema={request_count:{type:'number',unit:'count',description:{en:'Video generation unit price',zh:'视频生成单价'}},seconds:{type:'number',unit:'second',description:{en:'Video generation unit price',zh:'视频生成单价'}},resolution:{enum:[...new Set([...documented.flatMap(([, , , values])=>values),'720P','1080P','4K','4k'])],description:{en:'Requested video resolution',zh:'请求视频分辨率'}}};
const meta={apiVersion:1,key:'fenglang_video',name:'风浪云视频',version:'2.1.8',author:{name:'TripsCoder'},icon:'text:FL',description:{en:'Video generation through the Fenglang Cloud API',zh:'通过风浪云接口生成视频'},website:'https://fenglang.cloud/',baseUrl:'https://fenglang.cloud/open/v1',auth:'api_key',models:['seedance-2.5',...Object.keys(official.modelRules)],fetchMode:'per_task',protocols:['openai_video'],requiredCapabilities:['duration-auto@1'],modelDiscovery:{path:'/pricing',format:'fenglang_video_catalog',sourceUrl:discoverySource.url,sourceSha256:discoverySource.sha256},parameterInterfaces:{[id]:contract,[official.id]:official},usageSchema,
  usageProfiles:Object.entries(official.modelRules).map(([model,rule])=>({models:[model],schema:{tokens:{type:'number',unit:'token',description:{en:'Video generation token unit price',zh:'视频生成 Token 单价'}},resolution:{enum:rule.parameters.resolution.enum,description:{en:'Output video resolution',zh:'输出视频分辨率'}},video_input:{enum:['none','video'],description:{en:'Reference video input',zh:'参考视频输入'}}},examples:[{label:'720p · 4s',facts:{tokens:86400,resolution:'720p',video_input:'none'}}]})),
};
// The configuration UI consumes both the execution interface and its source
// document list. Keep the document projection derived from the same contract.
const projection = {
  key:meta.key,name:meta.name,baseURL:meta.baseUrl,docsURL:meta.website,
  models:{},interfaces:meta.parameterInterfaces,
  documents:Object.values(meta.parameterInterfaces).map(entry=>({
    id:entry.id,title:entry.title,method:entry.method,path:entry.path,
    description:'Canonical channel parameters projected from the reviewed API document; the plugin driver owns upstream field encoding',
    source:entry.source,
    schema:{type:'object',properties:Object.fromEntries(Object.entries(entry.parameters).map(([name,rule])=>[name,rule.definition])),required:Object.entries(entry.parameters).filter(([,rule])=>rule.required).map(([name])=>name)},
  })),
  warnings:[...contract.pending,...official.pending,...official.modelRules['doubao-seedance-2-6-261215'].pending],
};
const catalogFile=new URL('../../pkg/modelconfig/fenglang_video.catalog.json',root);
if (process.argv.includes('--sync-catalog')) fs.writeFileSync(catalogFile,JSON.stringify(projection,null,2)+'\n');
if (check && JSON.stringify(JSON.parse(fs.readFileSync(catalogFile,'utf8')))!==JSON.stringify(projection)) throw new Error('Stale Fenglang catalog');
const compiled='// Generated by build.mjs from reviewed Fenglang public documentation. Do not edit.\nexport const meta = '+JSON.stringify(meta,null,2)+';\n'+read('plugin.js').toString()+'\n'+read('official.js').toString();
const lock={format:'fenglang-video-sources/v1',policy:'../juhefuwu/docs/operations/upstream-channel-troubleshooting.md#imported-parameter-policy',sources:[...sources,...officialSources,discoverySource,resolutionSource],readOnlyProbes:{historicalPublicPricing:401,pricing:200,publicVideoCatalog:200,apiKeyUsed:true,officialModelAccessVerified:false},modelDeclarations:{status:'live-discovery-required-not-static-fallback',static:meta.models,exactPublicIDs:[...documented.map(row=>row[0]),...Object.keys(official.modelRules)]},pending:[...contract.pending,...official.pending],securityReferences:['https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html','https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html'],securityControls:['TLS API credentials only on configured origin','Untrusted result URLs credentialless','Canonical authenticated fallback from host-pinned task ID','Host SSRF and cross-origin redirect stripping','No credentials in rendered response or failure text'],accountPricesImported:false,paidCalls:0};
const manifest={format:'fenglang-video-build/v1',key:meta.key,version:meta.version,interface:id,inputs:Object.fromEntries(['build.mjs','plugin.js','official.js','official-contract.mjs',discoverySource.file,resolutionSource.file,...sources.map(item=>item.file),...officialSources.map(item=>item.file)].map(name=>[name,digest(read(name))])),file:'fenglang_video.plugin.js',sha256:digest(compiled),status:'account-models-and-pricing-not-configured'};
for (const [name,value] of [['sources.lock.json',JSON.stringify(lock,null,2)+'\n'],['dist/fenglang_video.plugin.js',compiled],['dist/manifest.json',JSON.stringify(manifest,null,2)+'\n']]) {
  const file=new URL(name,root);
  if (check) { if(fs.readFileSync(file,'utf8')!==value) throw new Error('Stale artifact '+name); }
  else fs.writeFileSync(file,value);
}
console.log(JSON.stringify(manifest));
