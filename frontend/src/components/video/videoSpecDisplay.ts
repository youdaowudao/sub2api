import type { VideoModelCombination } from '@/api/modelPlaza'
import {adminQuotes,quoteKey,type AdminOfficial} from './videoOfficialComparison'
import type { VideoCatalogModel, VideoCatalogLineCost, VideoCatalogModelCost } from '@/api/videoModels'

export function splitModelName(id: string) {
 const i = id.search(/[(（]/)
 if (i <= 0) return { main: id, sub: '' }
 return { main: id.slice(0, i), sub: id.slice(i + 1).replace(/[)）]\s*$/, '') }
}
export function modelFamily(id: string) { const m = id.toLowerCase().match(/^[a-z]+/); return m ? m[0] : id.slice(0, 1).toLowerCase() }
function djb2(s: string) { let h = 5381; for (const ch of s) h = ((h * 33) ^ ch.codePointAt(0)!) >>> 0; return h }
export function familyIndex(id: string) { return djb2(modelFamily(id)) % 6 }
export function monogram(id: string) { return (modelFamily(id)[0] || '#').toUpperCase() }
export function resolutionClass(r: string) { const n = parseInt(r, 10); return 'vm-res-' + ([360, 480, 720, 1080, 2160].includes(n) ? n : 'other') }
export function resolutionLabel(r: string) { return r.toUpperCase() }
export function resolutionOrder(a: string, b: string) { return (parseInt(a, 10) || 0) - (parseInt(b, 10) || 0) || (a < b ? -1 : a > b ? 1 : 0) }
export function formatVideoPrice(v: number) {
 if (v !== 0 && Math.round(v * 1e6) === 0) return '¥' + v.toLocaleString('en-US', { maximumSignificantDigits: 2 })
 let s = (Math.round(v * 1e6) / 1e6).toFixed(6).replace(/0+$/, '')
 if ((s.split('.')[1] || '').length < 2) s = v.toFixed(2)
 return '¥' + s
}
export function hasSourceVideo(c: Combination) {
 return !!c.references.single_video_url_required
}
export function specLabel(spec:import('@/api/videoModels').VideoSpecPause,t:Translate){
 return [resolutionLabel(spec.resolution),durationText({seconds:{min:spec.min_seconds,max:spec.max_seconds}},t),t(spec.with_video?'videoSpecs.withVideo':'videoSpecs.withoutVideo')].join(' · ')
}
export function specTargets(c:Combination,seconds=c.seconds) {
 const base={resolution:c.resolution,with_video:c.references.min_videos>0}
 return seconds.values?seconds.values.map(s=>({...base,min_seconds:s,max_seconds:s})):[{...base,min_seconds:seconds.min,max_seconds:seconds.max}]
}
export function noteLines(c?:Combination,seconds=c?.seconds){
 return Object.entries(c?.notes??{}).filter(([s])=>!Number(s)||seconds?.values?.includes(Number(s))).map(([s,n])=>Number(s)?s+'s · '+n:n)
}
export function includedReference(c: Combination | undefined) {
 return !!c && c.references.min_videos > 0 && !c.price.reference_billing_mode
}
// Lower bound of cost profit at the declared maximum reference quantity.
// For two per-second prices with uniform costs, the ratio is monotone in T/S;
// the minimum allowed S gives its largest feasible value. Compare with T=0
// as a conservative lower bound (do not claim a measured order profit).
// With several routes the catalog does not identify each route's limits for
// this combination; omit the whole-order estimate rather than mix limits.
export function worstOrderMargin(row: AdminRow): number | null {
 if (row.price.reference_billing_mode !== 'reference_seconds' || row.price.unit !== 'per_output_second' ||
     !Number.isFinite(row.price.amount) || row.price.reference_price_per_second == null ||
     !Number.isFinite(row.price.reference_price_per_second) || row.price.reference_price_per_second < 0 || row.costs.length !== 1) return null
 const values: number[] = []
 for (const c of row.combinations) {
  // A merged discrete tier can have different reference cost rules; the
  // aggregated reference cost is a maximum, not a per-duration cost.
  if (c.seconds.values && c.seconds.values.length !== 1) return null
  const sec = c.seconds.values ? c.seconds.values[0] : c.seconds.min, limits = c.references.upstream_duration_limits
  if (!Number.isFinite(sec) || sec <= 0 || !limits) return null
  const caps = [limits.video_total_max_seconds, limits.video_max_seconds != null && c.references.max_videos != null ? limits.video_max_seconds * c.references.max_videos : undefined, limits.video_total_le_output ? sec : undefined]
    .filter((v): v is number => v != null && Number.isFinite(v) && v > 0)
  if (!caps.length) return null
  const cap = Math.min(...caps)
  for (const line of row.costs) {
   const cost = line.cost, ref = line.reference_cost_per_second
   if (!cost || cost.unit !== 'per_output_second' || cost.min !== cost.max || !Number.isFinite(cost.min) || cost.min <= 0 ||
       ref == null || !Number.isFinite(ref) || ref < 0) return null
   for (const t of [0, cap]) {
    const sale = row.price.amount * sec + row.price.reference_price_per_second * t
    const purchase = cost.min * sec + ref * t
    const margin = (sale - purchase) / purchase * 100
    if (!Number.isFinite(margin)) return null
    values.push(margin)
   }
  }
 }
 return values.length ? Math.min(...values) : null
}
export function startSecond(sec: { min?: number; values?: number[] }) { return sec.values?.length ? sec.values[0] : sec.min! }
export type Combination = VideoModelCombination
export type Seconds = Combination['seconds']
export type Translate = (key: string, args?: Record<string, unknown>) => string
export interface DisplayFilter { resolution?: string; material?: string }
type QuotePair = { no?: Combination; ref?: Combination }
type QuoteStage = QuotePair & { variants?: QuotePair[] }
export interface UserRow extends QuoteStage {
 res: string[]; seconds: Seconds
 steps?: (QuoteStage & { s: number })[]
}
export interface AdminRow {
 quote?:AdminOfficial
 res: string[]; seconds: Seconds; price: Combination['price']; costs: VideoCatalogLineCost[]
 modes: ('no' | 'ref')[]; combinations: Combination[]
}
export function materialMatches(c: Combination, material?: string) {
 return !material || (material === 'images' ? (c.references.max_images ?? 0) > 0 : material === 'videos' ? (c.references.max_videos ?? 0) > 0 : (c.references.max_audios ?? 0) > 0)
}
function without(c: Combination | undefined, ladder = false) {
 if (!c) return undefined
 const { resolution: _resolution, ...rest } = c
 void _resolution
 if (!ladder) return rest
 const { seconds: _seconds, price, ...other } = rest
 void _seconds
 const { amount: _amount, ...priceRest } = price
 void _amount
 return { ...other, price: priceRest }
}
function compareRows(a: {res: string[];seconds: Seconds}, b: {res:string[];seconds:Seconds}) {
 return resolutionOrder(a.res[0], b.res[0]) || startSecond(a.seconds) - startSecond(b.seconds)
}
export function buildUserRows(combinations: Combination[], filter: DisplayFilter = {}): UserRow[] {
 const paired: UserRow[] = []
 const groups = new Map<string, Combination[]>()
 for (const c of combinations) {
  const key = JSON.stringify([c.resolution,c.seconds])
  const group = groups.get(key) ?? []
  group.push(c);groups.set(key,group)
 }
 for (const cs of groups.values()) {
  const no=cs.filter(c=>c.references.min_videos===0),ref=cs.filter(c=>c.references.min_videos>0)
  paired.push({res:[cs[0].resolution],seconds:cs[0].seconds,no:no[0],ref:ref[0]})
  for(const c of no.slice(1))paired.push({res:[c.resolution],seconds:c.seconds,no:c})
  for(const c of ref.slice(1))paired.push({res:[c.resolution],seconds:c.seconds,ref:c})
 }
 const merged: UserRow[] = []
 const key = (r:UserRow) => JSON.stringify([r.seconds, without(r.no), without(r.ref)])
 for (const row of paired) {
  if (filter.resolution && row.res[0] !== filter.resolution) continue
  if (![row.no,row.ref].some(c => c && materialMatches(c, filter.material))) continue
  const hit = merged.find(r => !r.res.includes(row.res[0]) && key(r) === key(row))
  if (hit) {
   hit.res = [...new Set([...hit.res,...row.res])].sort(resolutionOrder)
   hit.variants ??= [{ no: hit.no, ref: hit.ref }]
   hit.variants.push({ no: row.no, ref: row.ref })
  }
  else merged.push({...row})
 }
 const out: UserRow[] = []
 const candidate = (r:UserRow) => (r.seconds.values ? r.seconds.values.length === 1 : r.seconds.min === r.seconds.max) && !r.no?.price.reference_billing_mode && !r.ref?.price.reference_billing_mode
 const ladderKey = (r:UserRow) => JSON.stringify([r.res,without(r.no,true),without(r.ref,true)])
 const used = new Set<UserRow>()
 for (const row of merged) {
  if (used.has(row)) continue
  const group = candidate(row) ? merged.filter(r => candidate(r) && ladderKey(r) === ladderKey(row)) : [row]
  if (group.length < 2 || new Set(group.map(r => startSecond(r.seconds))).size !== group.length) { out.push(row); continue }
  group.forEach(r => used.add(r))
  const steps = group.map(r => ({s:startSecond(r.seconds),no:r.no,ref:r.ref,variants:r.variants})).sort((a,b) => a.s-b.s)
  out.push({...row,seconds:{values:steps.map(s => s.s)},steps})
 }
 return out.sort((a,b) => compareRows(a,b) || Number(!a.no) - Number(!b.no))
}
export function costLevel(costs: VideoCatalogLineCost[], price: Combination['price'], L: number, costUnavailable = false) {
 if (costUnavailable || !costs.length) return {level:'unk' as const, margin:null, worst:null}
 const missing = costs.find(c => c.cost === null)
 if (missing) return {level:'unk' as const, margin:null, worst:missing}
 const marginOf = (c:VideoCatalogLineCost) => Math.min(...[c.margin_percent,price.reference_billing_mode === 'reference_seconds' ? c.reference_margin_percent : null].filter((v): v is number => v !== null), Infinity)
 let worst = costs[0]
 for (const c of costs) if (marginOf(c) < marginOf(worst)) worst = c
 const margin = Number.isFinite(marginOf(worst)) ? marginOf(worst) : null
 const level = margin === null ? 'ok' : margin < 0 ? 'neg' : margin < L ? 'lo' : 'ok'
 return {level, margin, worst}
}
export function buildAdminRows(model: VideoCatalogModel, filter: DisplayFilter & { cost?: VideoCatalogModelCost; line?: number; costUnavailable?: boolean; onlyLow?: boolean; saved?:Record<string,import('@/api/videoModels').VideoOfficialComparison>;invalid?:boolean;officialFilter?:string } = {}): AdminRow[] {
 const rows: AdminRow[] = []
 const lookup=adminQuotes(model,filter.saved,filter.invalid)
 const constraints=(c:Combination)=>[c.required_aspect_ratios,c.references.single_video_url_required,c.references.allow_frames_with_references,c.references.allow_last_frame_without_first,c.references.count_frames_as_images,c.references.allow_previous_video,c.references.allow_mute_voice,c.upstream_success,c.notes]
 const identity=(r:AdminRow)=>[r.seconds,r.price,r.costs,constraints(r.combinations[0]),quoteKey(r.quote??{})]
 model.video.combinations.forEach((c,i) => {
  const costs = filter.cost?.combinations[i] ?? []
  const level = costLevel(costs,c.price,filter.line ?? 50,filter.costUnavailable).level
  if (filter.resolution && filter.resolution !== c.resolution || !materialMatches(c,filter.material) || filter.onlyLow && level !== 'lo' && level !== 'neg') return
  const side = c.references.min_videos > 0 ? 'ref' : 'no'
  const seconds=c.seconds.values?.length?c.seconds.values:[0]
  const quotes=seconds.map(s=>lookup(i,s))
  const split=quotes.some(q=>JSON.stringify(quoteKey(q))!==JSON.stringify(quoteKey(quotes[0])))
  for(const [j,quote] of (split?quotes:quotes.slice(0,1)).entries()){
   if(filter.officialFilter==='missing'&&(quote.offer||quote.reason==='officialDenied'))continue
   if(filter.officialFilter==='unavailable'&&!quote.offer?.unavailable)continue
   const row:AdminRow={res:[c.resolution],seconds:split?{values:[seconds[j]]}:c.seconds,price:c.price,costs,modes:[side],combinations:[c],quote}
   const key=JSON.stringify(identity(row))
   const hit=rows.find(r=>r.res[0]===c.resolution&&JSON.stringify(identity(r))===key&&!r.modes.includes(side))
   if(hit){hit.modes=['no','ref'];hit.combinations.push(c)}
   else rows.push(row)
  }
 })
 const out: AdminRow[] = []
 for (const r of rows) {
  const key = JSON.stringify([identity(r),r.modes,r.combinations.map(c=>c.references)])
  const hit = out.find(x => JSON.stringify([identity(x),x.modes,x.combinations.slice(0,x.modes.length).map(c=>c.references)]) === key)
  if (hit) { hit.res = [...new Set([...hit.res,...r.res])].sort(resolutionOrder); hit.combinations.push(...r.combinations) }
  else out.push({...r,res:[...r.res],combinations:[...r.combinations]})
 }
 return out.sort((a,b) => compareRows(a,b) || Number(!a.modes.includes('no')) - Number(!b.modes.includes('no')))
}
export function durationText(row: Pick<UserRow,'seconds'|'steps'>, t:Translate) {
 if (row.steps) return t('videoSpecs.secondsLadder',{min:row.steps[0].s,max:row.steps[row.steps.length-1].s,count:row.steps.length})
 const sec = row.seconds
 return sec.values ? t('videoSpecs.secondsValues',{values:sec.values.join(' · ')}) : sec.min === sec.max ? t('videoSpecs.secondsOne',{seconds:sec.min}) : t('videoSpecs.secondsRange',{min:sec.min,max:sec.max})
}
export function missingPriceKey(row:UserRow, side:'no'|'ref', combinations:Combination[]) {
 const inRange = (sec:number,s:Seconds) => s.values ? s.values.includes(sec) : sec >= s.min && sec <= s.max
 const overlap = (a:Seconds,b:Seconds) => a.values ? a.values.some(v => inRange(v,b)) : b.values ? b.values.some(v => inRange(v,a)) : a.min <= b.max && b.min <= a.max
 if (combinations.some(c => (c.references.min_videos>0) === (side==='ref') && row.res.includes(c.resolution) && overlap(row.seconds,c.seconds))) return 'videoSpecs.otherRows'
 return side === 'no' ? 'videoSpecs.refRequired' : row.no?.reference_video_status ? 'modelPlaza.video.status.'+row.no.reference_video_status : 'videoSpecs.refNotInRange'
}
export function materialSummary(row:UserRow) {
 const cs = [row.no,row.ref].filter((c):c is Combination => !!c)
 const shared = <K extends keyof Combination['references']>(key:K) => cs.every(c => c.references[key] === cs[0].references[key]) ? cs[0]?.references[key] : undefined
 return { images:shared('max_images'), videos:row.ref?.references.max_videos, audios:shared('max_audios'), first:shared('allow_first_frame'),last:shared('allow_last_frame'),total:shared('max_total'),textOnly:cs.every(c => c.references.max_images === 0 && c.references.max_audios === 0 && (c.references.max_videos === 0 || c.references.max_videos === undefined) && c.references.allow_first_frame === false && c.references.allow_last_frame === false && !c.references.allow_previous_video) }
}
export function referenceDetails(c:Combination,t:Translate,formatBytes:(n:number)=>string) {
 const r=c.references
 const known=(v:number|undefined)=>v===undefined?t('videoSpecs.unknown'):String(v)
 const yn=(v:boolean|undefined)=>v===undefined?t('videoSpecs.unknown'):t(v?'videoSpecs.yes':'videoSpecs.no')
 const info=[t('videoSpecs.firstFrame')+': '+yn(r.allow_first_frame),t('videoSpecs.lastFrame')+': '+yn(r.allow_last_frame),t('videoSpecs.audioOnly')+': '+yn(r.allow_audio_only),t('videoSpecs.imageRequired')+': '+yn(r.require_image_or_video),'Base64: '+yn(r.allow_image_base64),t('videoSpecs.imageBytes')+': '+(r.image_base64_max_bytes===undefined?t('videoSpecs.unknown'):formatBytes(r.image_base64_max_bytes)),t('videoSpecs.totalBytes')+': '+(r.base64_total_max_bytes===undefined?t('videoSpecs.unknown'):formatBytes(r.base64_total_max_bytes))]
 if(r.allow_first_frame||r.allow_last_frame)info.push(t(r.allow_frames_with_references?'videoSpecs.framesWithReferences':'videoSpecs.framesExclusive'))
 if(r.allow_last_frame)info.push(t(r.allow_last_frame_without_first?'videoSpecs.lastFrameAlone':'videoSpecs.lastNeedsFirst'))
 if(r.count_frames_as_images)info.push(t('videoSpecs.framesCountAsImages'))
 if(r.allow_previous_video)info.push(t('videoSpecs.previousVideo'))
 if(r.allow_mute_voice)info.push(t('videoSpecs.muteVoice'))
 const l=r.upstream_duration_limits
 info.push(t('videoSpecs.videoMin')+': '+known(l?.video_min_seconds),t('videoSpecs.videoMax')+': '+known(l?.video_max_seconds),t('videoSpecs.videoTotal')+': '+known(l?.video_total_max_seconds),t('videoSpecs.withinOutput')+': '+yn(l?.video_total_le_output),t('videoSpecs.audioTotal')+': '+known(l?.audio_total_max_seconds))
 return info
}
export function detailItems(c:Combination,t:Translate,formatBytes:(n:number)=>string,body:number) {
 const r=c.references
 const known=(v:number|undefined)=>v===undefined?t('videoSpecs.unknown'):String(v)
 return [...(c.required_aspect_ratios?.length?[t('videoSpecs.aspectRequired',{values:c.required_aspect_ratios.join(' / ')})]:[]),...(r.single_video_url_required?[t('videoSpecs.requiredLink')]:[]),...[['images',r.max_images],...(r.min_videos>0?[['videos',r.max_videos]]:[]),['audios',r.max_audios],['total',r.max_total]].map(([key,v])=>t('videoSpecs.'+key)+': '+known(v as number|undefined)),...(r.min_videos>0?[t('videoSpecs.minVideos',{count:r.min_videos})]:[]),...(c.reference_video_status?[t('modelPlaza.video.status.'+c.reference_video_status)]:[]),...referenceDetails(c,t,formatBytes),t('videoSpecs.bodyLimit',{size:formatBytes(body)})]
}
export function referenceCaps(c:Combination,t:Translate) {
 const l=c.references.upstream_duration_limits
 return [...(l?.video_total_max_seconds!==undefined?[t('modelPlaza.video.videoTotalSeconds',{seconds:l.video_total_max_seconds})]:[]),...(l?.video_max_seconds!==undefined?[t('videoSpecs.refSingleMax',{seconds:l.video_max_seconds})]:[]),...(l?.video_total_le_output?[t('modelPlaza.video.videoWithinOutput')]:[])]
}
export function profitText(margin:number|null,main=false) {return margin===null?'—':(margin>=0?'+':'−')+(main?Math.abs(margin).toFixed(1):Math.abs(Math.round(margin)))+'%'}
export function profitWidth(margin:number,L:number) { return L>0?Math.max(0,Math.min(100,margin/(2*L)*100)):margin>=0?100:0 }

export const ICON = {

 img:'<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="3" width="18" height="18" rx="3"/><circle cx="9" cy="9" r="2"/><path d="m21 15-3.1-3.1a2 2 0 0 0-2.8 0L6 21"/></svg>',
 vid:'<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="2" y="6" width="14" height="12" rx="2"/><path d="m16 13 5.2 3.5a.5.5 0 0 0 .8-.4V7.9a.5.5 0 0 0-.8-.4L16 11"/></svg>',
 aud:'<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M9 18V5l12-2v13"/><circle cx="6" cy="18" r="3"/><circle cx="18" cy="16" r="3"/></svg>',
 frame:'<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="5" width="7" height="14" rx="1.5"/><rect x="14" y="5" width="7" height="14" rx="1.5"/></svg>',
 copy:'<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="9" y="9" width="12" height="12" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>',
 search:'<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/></svg>',
 refresh:'<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 12a9 9 0 0 1-15.5 6.2L3 16"/><path d="M3 12a9 9 0 0 1 15.5-6.2L21 8"/><path d="M21 3v5h-5"/><path d="M3 21v-5h5"/></svg>',
 info:'<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><circle cx="12" cy="12" r="9"/><path d="M12 11v5M12 8h.01"/></svg>',
 plus:'<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"><path d="M12 5v14M5 12h14"/></svg>',
 sort:'<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m3 8 4-4 4 4M7 4v16M21 16l-4 4-4-4M17 20V4"/></svg>',
 wrench:'<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M14.7 6.3a4 4 0 0 0 5 5L22 14l-8 8-2.3-2.3a4 4 0 0 0-5-5L2 10l8-8z"/></svg>',
 ext:'<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M15 3h6v6M10 14 21 3M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"/></svg>'
} as const

export type PendingKind = 'no_route' | 'missing_price' | 'no_sellable' | 'restricted' | 'shadowed' | 'unverifiable' | 'invalid' | 'stale_note' | 'disabled' | 'unchecked'
export interface PendingIssue {
 kind: PendingKind; model: string; price_card_index: number; restriction?: import('@/api/videoModels').VideoCatalogIssue['restriction']
 lines: import('@/api/videoModels').VideoCatalogIssue['lines']
 sources: import('@/api/videoModels').VideoSettingsSource[]
 note?: string
}
