import assert from 'node:assert/strict'
import fs from 'node:fs'
import vm from 'node:vm'
import test from 'node:test'
import {createHash} from 'node:crypto'
const read = file => fs.readFileSync(new URL(file,import.meta.url),'utf8')
const entries = JSON.parse(read('dist/candidates.json')).plugins
const drivers = new Map()
for (const entry of entries) {
  const source=read('dist/'+entry.file)
  assert.equal(createHash('sha256').update(source).digest('hex'),entry.sha256)
  const driver=vm.runInNewContext(source.replace(/^export /gm,'')+
    '\n;({meta,protocols,buildSubmitRequest,parseSubmitResponse,buildQueryRequest,extractUsage})',
    {utils:{uuid:()=> 'task_mock_123456789',base64:s=>Buffer.from(s).toString('base64')}})
  assert.equal(drivers.has(entry.key),false)
  drivers.set(entry.key,driver)
}
function submit(key, model, params, kind='video') {
  const driver=drivers.get(key)
  const ctx = {model,upstreamModel:model,operation:kind==='image'?'generate':'create',
    apiKey:'fixture',publicTaskId:'task_fixture_123456789',
    baseUrl:key==='kuaizi_video'?'https://supplier.example/ai-open-platform-api':'https://supplier.example',
    files:[],body:{kind:'json',value:{model,prompt:'Fixture',...params}}}
  const decoded=driver.protocols['openai_'+kind].decodeRequest(ctx)
  ctx.requestBody=decoded.requestBody
  const request=driver.buildSubmitRequest(ctx)
  const usage=driver.extractUsage(ctx)
  assert.equal(request.method,'POST')
  assert.match(request.url,/^https:\/\/supplier\.example\//)
  assert.doesNotMatch(JSON.stringify(request),/do-not-forward/)
  assert.ok(Object.keys(usage).length)
  return {driver,ctx,request,usage}
}
test('Seedance 2.6 accepts flat options and preserves explicit zero and false',()=>{
  const model='doubao-seedance-2-6-261215'
  const {driver,ctx,request,usage}=submit('fenglang_video',model,{
    resolution:'720p',duration:5,generate_audio:false,seed:0,return_last_frame:true,
    protocolTemplate:'do-not-forward',manualInterfaceFields:{},unknown:'do-not-forward',
    headers:{test:'do-not-forward'},extra:{seconds:301},metadata:{duration:301}})
  assert.equal(request.url,'https://supplier.example/api/v3/contents/generations/tasks')
  assert.equal(request.body.duration,5)
  assert.equal(request.body.generate_audio,false)
  assert.equal(request.body.return_last_frame,true)
  assert.equal(request.body.seed,0)
  assert.ok(usage.tokens>0)
  const submitted=driver.parseSubmitResponse(ctx,{statusCode:200,body:{id:'vendor_task_12345'}})
  const poll=driver.buildQueryRequest({...ctx,requestBody:undefined,state:submitted.state,taskId:submitted.taskId})
  assert.equal(poll.url,request.url+'/vendor_task_12345')
  assert.throws(()=>submit('fenglang_video',model,{resolution:'720p',duration:5,seconds:10}),/conflicting/)
  assert.throws(()=>submit('fenglang_video',model,{resolution:'720p',seconds:3601}),/seconds/)
  assert.throws(()=>submit('fenglang_video','unreviewed',{seconds:5}),/protocol/)
})
test('Image count is validated, billed and unrelated fields removed',()=>{
  const {request,usage}=submit('monkeyapi_image','gpt-image-2',{n:1,background_test:'do-not-forward'},'image')
  assert.equal(request.body.n,1)
  assert.equal(usage.image_count,1)
  for(const n of [0,-1,99999,1.25])assert.throws(()=>submit('monkeyapi_image','gpt-image-2',{n},'image'))
})
test('XCM canonical names keep the exact upstream ID and transport identity',()=>{
  const {request,usage}=submit('xcmapi_media','MiniMax-H3',{seconds:5,client_request_id:'do-not-forward'})
  assert.equal(request.body.model,'minimax-h3')
  assert.equal(request.body.client_request_id,'task_fixture_123456789')
  assert.equal(usage.seconds,5)
})
for (const [key,driver] of drivers){
  const metadata=driver.meta
  const profile=fs.existsSync(new URL('providers/'+key+'/profile.json',import.meta.url))?
    JSON.parse(read('providers/'+key+'/profile.json')):null
  for (const model of metadata.models){
    test(key+' / '+model,()=>{
      const p=profile?.models[model]
      const input={future_option:'do-not-forward'}
      const kind=p?.kind || (key==='monkeyapi_image'?'image':'video')
      if(kind==='video'){
        input.seconds=p?.defaultSeconds ?? p?.secondsChoices?.[0] ?? p?.fixedSeconds ?? p?.minSeconds ?? 5
        if (p?.minImages || p?.firstLastOnly) input.images=Array(p.minImages||1).fill('https://media.example.com/input.png')
        if (p?.minAudios) input.audios=Array(p.minAudios).fill('https://media.example.com/input.mp3')
        if (p?.anyImageOrAudio && !input.images && !input.audios) input.images=['https://media.example.com/input.png']
        if (model==='h3-video-frames') input.start_image_url='https://media.example.com/start.png'
        if (key==='newtoken_video'||key==='xiaoxiao_video'||p?.paisioArk||key==='fenglang_video') input.resolution='720p'
      }
      submit(key,model,input,kind)
    })
  }
}

test('Multipart image edit preserves the file reference and rejects duplicate counts',()=>{
  const driver=drivers.get('monkeyapi_image')
  const model='gpt-image-2'
  const body={kind:'multipart',fields:{prompt:['Fixture'],n:['1'],unknown:['do-not-forward']},
    files:[{field:'image',ref:'reference',mimeType:'image/png',size:100}]}
  const ctx={model,upstreamModel:model,operation:'edit',body,apiKey:'fixture',baseUrl:'https://supplier.example'}
  ctx.requestBody=driver.protocols.openai_image.decodeRequest(ctx).requestBody
  const req=driver.buildSubmitRequest(ctx)
  assert.equal(req.bodyType,'multipart')
  assert.equal(req.parts.find(part=>part.name==='image').fileRef,'reference')
  assert.equal(req.parts.find(part=>part.name==='n').value,'1')
  assert.doesNotMatch(JSON.stringify(req),/do-not-forward/)
  assert.equal(driver.extractUsage(ctx).image_count,1)
  body.fields.n.push('2')
  assert.throws(()=>driver.protocols.openai_image.decodeRequest(ctx),/n /)
})

test('Kuaizi mixed media keeps caller order and auto duration uses the documented precharge',()=>{
  const media=[
    {type:'reference_video',url:'https://media.example.com/input.mp4'},
    {type:'reference_image',url:'data:image/png;base64,AAAA'},
    {type:'reference_audio',url:'https://media.example.com/music.mp3'},
  ]
  const {request,usage}=submit('kuaizi_video','wan3.0-video',{media,duration:-1,resolution:'720P',generate_audio:false})
  assert.deepEqual(JSON.parse(JSON.stringify(request.body.input.media)),media)
  assert.equal(request.body.parameters.duration,-1)
  assert.equal(request.body.parameters.audio,false)
  assert.equal(usage.seconds,30)
})
