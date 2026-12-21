import fs from 'node:fs';
import crypto from 'node:crypto';

const root = new URL('./', import.meta.url);
const read = file => fs.readFileSync(new URL(file, root), 'utf8');
const sha = value => crypto.createHash('sha256').update(value).digest('hex');
const upstream = read('upstream-1.2.1.plugin.js');
const upstreamSHA256 = '6d2378921eaf7bb234938b7204f707cc00f2a27dfad97c1ee58eb660d2808eb5';
if (sha(upstream) !== upstreamSHA256) throw new Error('MiniMax-Meta 1.2.1 source changed; review required');

const baseNormalizer = `function metasoAPIBase(baseUrl) {
  const base = trimmed(baseUrl).replace(/\\/+$/, "");
  // Existing channels may use the origin; explicit API/proxy paths stay intact.
  return /^https?:\\/\\/[^/]+$/i.test(base) ? base + "/api" : base;
}

`;
const resolutionNormalizer = `function normalizeH3ResolutionInputs(req) {
  const request = Object.assign({}, req);
  if (req.metadata && typeof req.metadata === "object" && !Array.isArray(req.metadata)) {
    request.metadata = Object.assign({}, req.metadata);
    const metaso = req.metadata.metaso;
    if (metaso && typeof metaso === "object" && !Array.isArray(metaso)) {
      request.metadata.metaso = Object.assign({}, metaso);
    }
  }
  // Normalize only supplied, documented resolution inputs. Do not inject
  // defaults, widen the enum or mutate the host-owned request and metadata.
  for (const input of [request, objectValue(request.metadata), nestedMetasoMetadata(request)]) {
    for (const key of ["resolution", "metaso_resolution"]) {
      if (typeof input[key] !== "string") continue;
      const value = trimmed(input[key]).toLowerCase();
      const canonical = RESOLUTIONS.find(function (item) { return item.toLowerCase() === value; });
      if (canonical) input[key] = canonical;
    }
  }
  return request;
}

`;
let candidate = upstream;
for (const [from, to] of [
  ['version: "1.2.1",', 'version: "1.2.3",'],
  ['export function buildSubmitRequest(ctx) {', baseNormalizer + 'export function buildSubmitRequest(ctx) {'],
  ['ctx.baseUrl + "/minimax/v2/video_generation"', 'metasoAPIBase(ctx.baseUrl) + "/minimax/v2/video_generation"'],
  ['ctx.baseUrl + "/minimax/v2/query/video_generation/"', 'metasoAPIBase(ctx.baseUrl) + "/minimax/v2/query/video_generation/"'],
  ['function decodeOpenAiVideo(ctx) {', resolutionNormalizer + 'function decodeOpenAiVideo(ctx) {'],
  ['const req = Object.assign({}, ctx.body.value, { model: ctx.model });', 'const req = normalizeH3ResolutionInputs(Object.assign({}, ctx.body.value, { model: ctx.model }));'],
  ['const body = Object.assign({}, req, { model: ctx.model });', 'const body = normalizeH3ResolutionInputs(Object.assign({}, req, { model: ctx.model }));'],
  ['buildH3Body(requestBody, []);\n      return { kind: "submit", model: ctx.model, action: input.images.length ? "image_to_video" : "text_to_video", requestBody: requestBody };',
    'const normalizedRequest = normalizeH3ResolutionInputs(requestBody);\n      buildH3Body(normalizedRequest, []);\n      return { kind: "submit", model: ctx.model, action: input.images.length ? "image_to_video" : "text_to_video", requestBody: normalizedRequest };'],
  ['{ en: "Requested video duration in seconds.", zh: "请求的视频时长，单位为秒。" }', '{ en: "Video generation unit price", zh: "视频生成单价" }'],
  ['{ en: "Requested output resolution.", zh: "请求的输出分辨率。" }', '{ en: "Output video resolution", zh: "输出视频分辨率" }'],
  ['en: "Output duration tier; each resolution and tier has independent prices.",\n        zh: "输出时长档位；每种分辨率、每个时长档位可独立设置价格。"', 'en: "Output duration tier",\n        zh: "输出时长档位"'],
  ['{ en: "Input image materials beyond the first five.", zh: "超过前五张的输入图片素材数量。" }', '{ en: "Additional reference image unit price", zh: "额外参考图片单价" }'],
  ['en: "Reference video seconds, rounded up; reserve 15 seconds when metadata is unavailable, then settle upstream usage.",\n        zh: "参考视频总秒数向上取整；无元数据时预扣 15 秒，完成后按上游实际用量结算。"', 'en: "Reference video unit price",\n        zh: "参考视频单价"'],
]) {
  if (candidate.split(from).length !== 2) throw new Error('MiniMax-Meta patch anchor changed; review required: ' + from);
  candidate = candidate.replace(from, to);
}
const manifest = {
  format:'minimax-meta-base-url-compat/v1', key:'minimax-meta', version:'1.2.3',
  upstreamVersion:'1.2.1', upstreamSHA256,
  provenance:'Exact locally active 1.2.1 source, also matched the investigated production source; retained without modifying it',
  inputs:{'upstream-1.2.1.plugin.js':sha(upstream),'build.mjs':sha(read('build.mjs'))},
  file:'minimax-meta.plugin.js', sha256:sha(candidate),
  scope:'API Base compatibility and canonical supplied resolution inputs before host usage validation on Video JSON/multipart and Responses; usage display labels aligned with API authoring rules; enum, quantities, prices, auth, results and downloads unchanged',
};
for (const [file, content] of [
  ['dist/minimax-meta.plugin.js', candidate],
  ['dist/manifest.json', JSON.stringify(manifest,null,2)+'\n'],
]) {
  if (process.argv.includes('--check')) {
    if (read(file) !== content) throw new Error('Stale generated file: ' + file);
  } else {
    fs.mkdirSync(new URL('dist/',root),{recursive:true});
    fs.writeFileSync(new URL(file,root),content);
  }
}
console.log(JSON.stringify(manifest));
