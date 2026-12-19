import { describe, expect, it } from 'vitest'
import type { VideoModelCombination as C } from '@/api/modelPlaza'
import type { VideoCatalogLineCost, VideoCatalogModel } from '@/api/videoModels'
import { buildUserRows, buildAdminRows, costLevel, formatVideoPrice, materialSummary, missingPriceKey, profitWidth, splitModelName, familyIndex, hasSourceVideo, worstOrderMargin, referenceDetails } from '../videoSpecDisplay'
import { videoImpact } from '../videoImpact'
import { refreshOfficial, exampleQuote, validOfficialDraft, formatOfficialAmount, officialDiscountLabel, directDiscount } from '../videoOfficialComparison'
const combo=(resolution='720p',seconds:C['seconds']={min:5,max:15},ref=false,amount=1):C=>({resolution,seconds,references:{min_videos:ref?1:0,max_images:2,max_audios:0,max_videos:ref?1:0,max_total:3,allow_first_frame:false,allow_last_frame:false},price:{unit:'per_item',amount}})
const cost=(id:number,margin:number|null,reference:number|null=null):VideoCatalogLineCost=>({account_id:id,cost:{unit:'per_item',min:1,max:1},margin_percent:margin,reference_margin_percent:reference,reference_cost_per_second:reference===null?null:1})
describe('official price display',()=>{
 it('omits examples above the current reference billing cap after saving',()=>{
  const c=combo('720p',{min:5,max:15},true,3)
  c.price={...c.price,reference_price_per_second:.45,reference_billing_mode:'reference_seconds'}
  c.references.upstream_duration_limits={video_total_le_output:true}
  const key='720p/5/15/true/per_item/reference_seconds'
  const model={video:{combinations:[c]},official_slots:[{key,combination_index:0}]} as VideoCatalogModel
  refreshOfficial(model,{[key]:{examples:[5,10].map(reference_seconds=>({output_seconds:5,reference_seconds,amount:10}))}})
  expect(model.official_contexts?.[0]?.examples).toEqual([{output_seconds:5,reference_seconds:5,amount:10,discount:5.3}])
 })
 it('warns on effective routing headers without displaying them or warning about cost alone',()=>{
  const before={openai_videos:{cost_rules:[1]},header_override_enabled:true,header_overrides:{'X-Region':'old'}}
  const impact=videoImpact(before,{...before,header_overrides:{'X-Region':'new'}},[1],[1])
  expect(impact).toEqual({risk:true,groupIDs:[1],models:[]})
  expect(videoImpact(before,{...before,openai_videos:{cost_rules:[2]}},[1],[1])).toBeUndefined()
 })
 it('prices each duration independently and adds the billed reference seconds once',()=>{
  const c=combo('720p',{min:5,max:15},false,7.2)
  const short={output_seconds:5,reference_seconds:0,amount:4}
  expect(exampleQuote(c,short)).toEqual({amount:7.2,discount:18})
  expect(exampleQuote(c,{...short,output_seconds:15,amount:12})).toEqual({amount:7.2,discount:6})
  c.price={unit:'per_item',amount:3,reference_price_per_second:.45,reference_billing_mode:'reference_seconds'}
  const withRef={...short,reference_seconds:5,amount:4.757}
  expect(exampleQuote(c,withRef).amount).toBe(5.25)
  c.price={...c.price,unit:'per_output_second',amount:.56,reference_price_per_second:.26}
  expect(exampleQuote(c,withRef)).toEqual({amount:4.1,discount:8.6})
  const valid=(examples:typeof short[])=>validOfficialDraft({amount:'',discount:'',examples},'720p/5/15/true/per_output_second/reference_seconds')
  expect(valid([withRef])).toBe(true)
  expect(valid([short])).toBe(false)
  expect(valid([withRef,withRef])).toBe(false)
  expect(valid([{...withRef,output_seconds:4}])).toBe(false)
 })
 it('retains reference seconds for included fees, independent of official rates',()=>{
  const c=combo('1080p',{min:5,max:30},true)
  c.price={unit:'per_output_second',amount:2.62}
  const example={output_seconds:5,reference_seconds:5,aspect_ratio:'16:9',output_unit:'per_second' as const,output_price:3.472,reference_price_per_second:1}
  const draft={amount:'4',discount:'',examples:[example]}
  expect(validOfficialDraft(draft,'1080p/5/30/true/per_output_second/')).toBe(true)
  expect(validOfficialDraft(draft,'1080p/5/30/false/per_output_second/')).toBe(false)
  expect(exampleQuote(c,example)).toEqual({amount:13.1,discount:5.9})
 })
 it('rounds both the decimal discount check and labels consistently',()=>{
  expect(directDiscount(.01,.40)).toBe(.3)
  expect(directDiscount(0,.4)).toBe(0)
  expect(directDiscount(1e-8,.4)).toBe(.01)
  expect(officialDiscountLabel(10.7)).toEqual({key:'officialMultiple',value:'1.07'})
  expect(officialDiscountLabel(0)).toEqual({key:'officialFold',value:'0'})
  expect(officialDiscountLabel(.01)).toEqual({key:'officialFold',value:'<0.1'})
 })
 it('keeps extreme but valid reference amounts and multiples compact',()=>{
  expect(formatOfficialAmount(1e-40)).toBe('¥1e-40')
  expect(formatOfficialAmount(Number.MAX_VALUE)).toBe('¥1.8e+308')
  expect(formatOfficialAmount(1.06)).toBe('¥1.06')
  expect(officialDiscountLabel(1e41)).toEqual({key:'officialMultiple',value:'1e+40'})
 })
})
describe('customer rows A6',()=>{
 it('keeps different continuation and frame capabilities visible by specification',()=>{
  const old=combo(), extended=combo('1080p')
  Object.assign(extended.references,{allow_first_frame:true,allow_last_frame:true,allow_frames_with_references:true,allow_last_frame_without_first:true,count_frames_as_images:true,allow_previous_video:true,allow_mute_voice:true})
  const combinations=[old,extended]
  expect(buildAdminRows({id:'fixture',video:{combinations}} as VideoCatalogModel)).toHaveLength(2)
  expect(buildUserRows(combinations)).toHaveLength(2)
  const details=referenceDetails(extended,k=>k,String)
  expect(details).toContain('videoSpecs.previousVideo')
  expect(details).toContain('videoSpecs.muteVoice')
  expect(details).toContain('videoSpecs.lastFrameAlone')
  expect(details).not.toContain('videoSpecs.lastNeedsFirst')
  expect(details).not.toContain('videoSpecs.framesExclusive')
 })
 it('does not merge different upstream outcomes across modes or resolutions',()=>{
  const first=combo(), second=combo('720p',undefined,true), third=combo('1080p')
  first.upstream_success={scope:'spec',kind:'output',percent:0,start:'a',end:'b',updated_at:'c',expires_at:'d'}
  second.upstream_success={...first.upstream_success,percent:50}
  third.upstream_success={...first.upstream_success,percent:90}
  const combinations=[first,second,third]
  const model={id:'a',video:{combinations}} as VideoCatalogModel
  expect(buildAdminRows(model)).toHaveLength(3)
  const rows=buildUserRows(combinations)
  expect(rows).toHaveLength(2)
  expect(rows[0].no?.upstream_success?.percent).toBe(0)
  expect(rows[0].ref?.upstream_success?.percent).toBe(50)
  expect(rows[1].no?.upstream_success?.percent).toBe(90)
 })
 it('merges four resolutions after pairing, retains whole row for material filter and sorts',()=>{
  const cs=['1080p','360p','720p','480p'].flatMap(r=>[combo(r),combo(r,undefined,true)])
  const rows=buildUserRows(cs,{material:'videos'})
  expect(rows).toHaveLength(1);expect(rows[0].res).toEqual(['360p','480p','720p','1080p'])
  expect(rows[0].no).toBeDefined();expect(rows[0].ref).toBeDefined()
  expect(buildUserRows(cs,{resolution:'720p'})[0].res).toEqual(['720p'])
 })
 it('merges six single durations to one ladder; dynamic prices stay separate',()=>{
  const cs=[30,5,10,15,20,25].map(s=>combo('720p',{values:[s]},false,s/10))
  const rows=buildUserRows(cs)
  expect(rows).toHaveLength(1);expect(rows[0].steps?.map(s=>s.s)).toEqual([5,10,15,20,25,30])
  expect(rows[0].steps?.[0].no?.price.amount).toBe(.5)
  cs.forEach(c=>c.price.reference_billing_mode='reference_seconds')
  expect(buildUserRows(cs)).toHaveLength(6)
 })
 it('keeps duplicate modes, and explains overlapping differently tiered modes only as other rows',()=>{
  const no=combo(),ref=combo('720p',{min:5,max:10},true)
  const rows=buildUserRows([no,ref])
  expect(rows).toHaveLength(2)
  expect(missingPriceKey(rows.find(r=>r.no)!, 'ref',[no,ref])).toBe('videoSpecs.otherRows')
  expect(missingPriceKey(rows.find(r=>r.ref)!, 'no',[no,ref])).toBe('videoSpecs.otherRows')
  ref.seconds={min:20,max:25}
  expect(missingPriceKey(buildUserRows([no])[0],'ref',[no,ref])).toBe('videoSpecs.refNotInRange')
  expect(missingPriceKey(buildUserRows([ref])[0],'no',[no,ref])).toBe('videoSpecs.refRequired')
  expect(buildUserRows([no,{...no}])).toHaveLength(2)
  ref.seconds=no.seconds
  expect(buildUserRows([no,{...no},ref,{...ref}])).toHaveLength(3)
 })
 it('preserves every value in multiple-value duration buckets instead of turning them into a ladder',()=>{
  const rows=buildUserRows([combo('720p',{values:[5,10]},false,1),combo('720p',{values:[15,20]},false,2)])
  expect(rows).toHaveLength(2)
  expect(rows.map(r=>r.seconds.values)).toEqual([[5,10],[15,20]])
  expect(rows.every(r=>!r.steps)).toBe(true)
 })
 it('only shows shared known material fields, and preserves nonzero tiny CNY',()=>{
  const no=combo(),ref=combo('720p',undefined,true)
  ref.references.max_images=1;delete ref.references.max_audios
  const summary=materialSummary({res:['720p'],seconds:no.seconds,no,ref})
  expect(summary.images).toBeUndefined();expect(summary.audios).toBeUndefined();expect(summary.videos).toBe(1)
  expect(summary.textOnly).toBe(false)
  expect(formatVideoPrice(.000000005)).not.toBe('¥0.00');expect(formatVideoPrice(.53)).toBe('¥0.53');expect(formatVideoPrice(1)).toBe('¥1.00')
  expect(splitModelName('m（details）')).toEqual({main:'m',sub:'details'})
  expect(familyIndex('Grok-video')).toBe(familyIndex('grok-other'))
 })
})
describe('admin rows and levels A7',()=>{
 it('refuses to display profits with any missing cost or failed read',()=>{
  const missing={...cost(2,100),cost:null,cost_reason:'missing' as const}
  expect(costLevel([cost(1,500),missing],combo().price,50)).toMatchObject({level:'unk',margin:null,worst:missing})
  expect(costLevel([cost(1,500)],combo().price,50,true)).toEqual({level:'unk',margin:null,worst:null})
 })
 it('takes the worst entire line across base and reference, with stable ties and zero cost',()=>{
  const a=cost(1,80,200),b=cost(2,300,40)
  const price={...combo().price,reference_billing_mode:'reference_seconds' as const}
  expect(costLevel([a,b],price,50)).toMatchObject({level:'lo',margin:40,worst:b})
  expect(costLevel([cost(1,-.01)],price,0).level).toBe('neg')
  expect(costLevel([cost(1,50)],price,50).level).toBe('ok')
  expect(costLevel([cost(1,null)],price,50)).toMatchObject({level:'ok',margin:null})
  expect(costLevel([a,{...a,account_id:3}],price,50).worst?.account_id).toBe(1)
  expect(profitWidth(10,0)).toBe(100);expect(profitWidth(-1,0)).toBe(0);expect(profitWidth(50,50)).toBe(50)
 })
 it('filters before merging, merges modes and resolutions only with identical prices and costs',()=>{
  const model:VideoCatalogModel={id:'m',video:{protocol:'openai_video_relay',operations:['create'],max_create_body_bytes:1024,combinations:['480p','720p'].flatMap(r=>[combo(r),combo(r,undefined,true)])}}
  const costs={lines:[],combinations:model.video.combinations.map(()=>[cost(1,40)])}
  const all=buildAdminRows(model,{cost:costs})
  expect(all).toHaveLength(1);expect(all[0].modes).toEqual(['no','ref']);expect(all[0].combinations).toHaveLength(4)
  expect(buildAdminRows(model,{cost:costs,resolution:'720p'})[0].res).toEqual(['720p'])
  expect(buildAdminRows(model,{cost:costs,material:'videos'})[0].modes).toEqual(['ref'])
  expect(buildAdminRows(model,{cost:costs,onlyLow:true,line:0})).toHaveLength(0)
  expect(buildAdminRows(model,{cost:costs,onlyLow:true,line:50})).toHaveLength(1)
  costs.combinations[1]=[cost(2,60)]
  expect(buildAdminRows(model,{cost:costs})).toHaveLength(3)
 })
})

describe('reference pricing display bounds',()=>{
 it('uses the configured source video protocol for every model',()=>{
  const c=combo('720p',undefined,true)
  c.references={min_videos:1,max_videos:1}
  expect(hasSourceVideo(c)).toBe(false)
  c.references.single_video_url_required=true
  expect(hasSourceVideo(c)).toBe(true)
 })
 it('calculates the lower bound only for known uniform per-second costs and caps',()=>{
  const c=combo('720p',{min:5,max:15},true,.9)
  c.price.unit='per_output_second';c.price.reference_billing_mode='reference_seconds';c.price.reference_price_per_second=.095
  c.references.max_videos=3;c.references.upstream_duration_limits={video_total_max_seconds:15}
  const line={...cost(558,80,-52.5),cost:{unit:'per_output_second' as const,min:.5,max:.5},reference_cost_per_second:.2}
  const row={res:['720p'],seconds:c.seconds,price:c.price,costs:[line],modes:['ref' as const],combinations:[c]}
  expect(worstOrderMargin(row)).toBeCloseTo(7.7272727)
  expect(worstOrderMargin({...row,costs:[{...line,cost:null}]})).toBeNull()
  expect(worstOrderMargin({...row,costs:[line,{...line,account_id:559}]})).toBeNull()
  expect(worstOrderMargin({...row,combinations:[{...c,seconds:{values:[5,15]}}]})).toBeNull()
  expect(worstOrderMargin({...row,costs:[{...line,cost:{...line.cost,max:.6}}]})).toBeNull()
  c.references.upstream_duration_limits={video_total_le_output:true}
  expect(worstOrderMargin(row)).toBeCloseTo(42.142857)
  delete c.references.upstream_duration_limits
  expect(worstOrderMargin(row)).toBeNull()
 })
})

it('keeps different official prices separate for admin rows',()=>{
 const model={id:'test',video:{combinations:[combo(),combo('480p')]},official_comparisons:[
  {combination_index:0,amount:2,discount:5},{combination_index:1,amount:4,discount:2.5}
 ]} as VideoCatalogModel
 expect(buildAdminRows(model)).toHaveLength(2)
})
