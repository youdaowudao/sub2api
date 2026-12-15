import type { VideoCatalogModel, VideoOfficialComparison, VideoOfficialOffer, VideoOfficialExample, VideoOfficialContext } from '@/api/videoModels'
import { formatVideoPrice, resolutionOrder, type Combination, type UserRow } from './videoSpecDisplay'

export type OfficialDraft = { amount: string; discount: string; examples?:VideoOfficialExample[]; unavailable?:boolean }
export function draftFor(saved?:VideoOfficialComparison):OfficialDraft{
 return {amount:String(saved?.amount??''),discount:String(saved?.discount??''),examples:saved?.examples?.map(e=>({...e})),unavailable:saved?.unavailable}
}

function decimalInput(value: string): number {
  return /^(?:\d+(?:\.\d*)?|\.\d+)(?:e[+-]?\d+)?$/i.test(value) ? Number(value) : NaN
}

export function validOfficialDraft(draft: OfficialDraft, key?: string): boolean {
 if (draft.unavailable) return !draft.examples && !draft.amount
 if (draft.amount !== '' && !(Number.isFinite(decimalInput(draft.amount)) && decimalInput(draft.amount)>0)) return false
 if(!draft.examples)return true
 const slot=key?.split('/')
 const seen=new Set<string>()
 return draft.examples.length>0&&draft.examples.every(e=>{
   if(!Number.isInteger(e.output_seconds)||e.output_seconds<1||!Number.isFinite(e.reference_seconds)||e.reference_seconds<0)return false
   if(slot && (e.output_seconds<Number(slot[1])||e.output_seconds>Number(slot[2])||
     (slot[3]!=='true'&&(e.reference_seconds>0||e.reference_price_per_second))||(slot[5]==='reference_seconds'&&!e.reference_seconds)))return false
   const id=JSON.stringify([e.output_seconds,e.reference_seconds,e.aspect_ratio||''])
   if(seen.has(id))return false
   seen.add(id)
   const amount=officialTotal(e)
   return Number.isFinite(amount)&&amount>0&&(!e.aspect_ratio||/^[1-9]\d*:[1-9]\d*$/.test(e.aspect_ratio))
 })
}

export function officialDraftChanges(drafts: Record<string, OfficialDraft>, saved?: Record<string, VideoOfficialComparison>) {
 const changes: Record<string, VideoOfficialComparison | null> = {}
 for (const [key,draft] of Object.entries(drafts)) {
   if(!validOfficialDraft(draft,key))continue
   const before=saved?.[key]
   const amount=draft.amount===''?undefined:decimalInput(draft.amount)
   if(amount===before?.amount && !!draft.unavailable===!!before?.unavailable && JSON.stringify(draft.examples)===JSON.stringify(before?.examples))continue
   changes[key]=draft.unavailable?{unavailable:true}:amount||draft.examples?{...(amount?{amount}:{}),...(draft.examples?{examples:draft.examples}:{})}:null
 }
 return changes
}

function decimalParts(value: number) {
  const [digits, exponent = '0'] = value.toString().split('e')
  const [whole, fraction = ''] = digits.split('.')
  return { digits: BigInt(whole + fraction), exponent: Number(exponent) - fraction.length }
}

export function directDiscount(price:number,amount:number) {
 if(!Number.isFinite(amount)||amount<=0||!Number.isFinite(price)||price<0)return undefined
 const [a,b]=[price,amount].map(decimalParts)
 const scale=Math.min(a.exponent,b.exponent)
 const n=a.digits*10n**BigInt(a.exponent-scale), d=b.digits*10n**BigInt(b.exponent-scale)
 const ratio=n>0n&&100n*n<d?0.01:Number((200n*n+d)/(2n*d))/10
 return Number.isFinite(ratio)?ratio:undefined
}

function orderTotal(base:number,count:number,ref:number,seconds:number){
 const parts=[base,count,ref,seconds].map(decimalParts)
 const scale=Math.min(...parts.map(a=>a.exponent))
 const [a,b,c,d]=parts.map(p=>p.digits*10n**BigInt(p.exponent-scale))
 return Number(String(a*b+c*d)+'e'+(scale*2))
}

export function officialTotal(e:VideoOfficialExample){
 if(!e.output_unit)return e.amount??NaN
 const price=e.output_price??NaN, ref=e.reference_price_per_second??NaN
 if(![price,ref,e.output_seconds,e.reference_seconds].every(n=>Number.isFinite(n)&&n>=0)||ref>0&&!e.reference_seconds)return NaN
 return orderTotal(price,e.output_unit==='per_item'?1:e.output_seconds,ref,e.reference_seconds)
}

export type Offer = Partial<VideoOfficialOffer> & Partial<VideoOfficialContext>
type OfferLookup = Map<Combination, Map<number, Offer>>

// Keep decimal inputs exact until the display rounding step.
export function exampleQuote(combo:Combination, e:VideoOfficialExample){
 const amounts=[combo.price.amount,combo.price.unit==='per_item'?1:e.output_seconds,combo.price.reference_billing_mode?combo.price.reference_price_per_second??0:0,e.reference_seconds,officialTotal(e),1].map(decimalParts)
 const scale=Math.min(...amounts.map(a=>a.exponent))
 const [base,count,ref,seconds,price,one]=amounts.map(a=>a.digits*10n**BigInt(a.exponent-scale))
 const n=base*count+ref*seconds,d=price*one
 const amount=Number(String(n)+'e'+(scale*2))
 const discount=n>0n&&100n*n<d?0.01:Number((200n*n+d)/(2n*d))/10
 return {amount,discount}
}

function exampleApplies(c:Combination,e:VideoOfficialExample){
 if(!(officialTotal(e)>0)||c.required_aspect_ratios?.length&&!c.required_aspect_ratios.includes(e.aspect_ratio??''))return false
 if(c.seconds.values?.length?!c.seconds.values.includes(e.output_seconds):e.output_seconds<c.seconds.min!||e.output_seconds>c.seconds.max!)return false
 if(!e.reference_seconds)return !c.price.reference_billing_mode
 const r=c.references,l=r.upstream_duration_limits
 if(!r.min_videos)return false
 if(c.price.reference_billing_mode&&(!l||r.max_videos==null||c.price.reference_price_per_second==null||(!l.video_total_le_output&&l.video_total_max_seconds==null&&l.video_max_seconds==null)))return false
 if(l?.video_total_le_output&&e.reference_seconds>e.output_seconds)return false
 if(l?.video_total_max_seconds!=null&&e.reference_seconds>l.video_total_max_seconds)return false
 const count=Math.min(10,r.max_videos??10,r.max_total??10)
 for(let i=r.min_videos;i<=count;i++){
  if(l?.video_min_seconds!=null&&e.reference_seconds<orderTotal(l.video_min_seconds,i,0,0))continue
  if(l?.video_max_seconds==null||e.reference_seconds<=orderTotal(l.video_max_seconds,i,0,0))return true
 }
 return false
}

export function refreshOfficial(model:VideoCatalogModel,saved?:Record<string,VideoOfficialComparison>){
 model.official_comparisons=[]
 model.official_contexts=[]
 for(const {key,combination_index,seconds} of model.official_slots??[]){
  const c=model.video.combinations[combination_index],v=saved?.[key]
  if(!v||!c)continue
  const pos={combination_index,seconds}
  if(v.unavailable)model.official_contexts.push({...pos,unavailable:true})
  else if(v.examples){
   const examples=v.examples.filter(e=>exampleApplies(c,e)).map(e=>({...e,amount:officialTotal(e),discount:exampleQuote(c,e).discount}))
   if(examples.length)model.official_contexts.push({...pos,examples})
   else if(!v.amount)model.official_contexts.push({...pos,mismatch:true})
  }
  if(v.amount && !v.unavailable)model.official_comparisons.push({...pos,amount:v.amount,discount:directDiscount(c.price.amount,v.amount)})
 }
}

export type AdminOfficial = {offer?:Offer; reason?:string; saved?:VideoOfficialComparison}
export function adminQuotes(model:VideoCatalogModel,saved?:Record<string,VideoOfficialComparison>,invalid=false){
 const offers=indexOfficialOffers(model)
 const slots=new Map((model.official_slots??[]).map(s=>[s.combination_index+'/'+(s.seconds??0),s.key]))
 return (i:number,second:number):AdminOfficial=>{
  const offer=offers.get(model.video.combinations[i])?.get(second)
  const key=slots.get(i+'/'+second),value=key?saved?.[key]:undefined
  let reason:string|undefined
  if(invalid)reason='officialBad'
  else if(value?.examples&&value.examples.length!==offer?.examples?.length)reason='exampleMismatch'
  else if(!offer)reason=value?'officialBad':!model.official_slots?'officialDenied':Object.keys(saved??{}).length?'officialSlotEmpty':'officialEmpty'
  else if(offer.amount!=null&&offer.discount==null)reason='discountMismatch'
  return {offer,reason,saved:value}
 }
}
export function quoteKey(q:AdminOfficial){
 const {offer:o}=q
 return [o?.amount,o?.discount,o?.examples,o?.unavailable,q.reason,q.saved]
}

export function indexOfficialOffers(model: VideoCatalogModel): OfferLookup {
  const index: OfferLookup = new Map()
  for (const offer of [...(model.official_comparisons??[]),...(model.official_contexts??[])]) {
    const combo = model.video.combinations[offer.combination_index]
    if (!combo) continue
    let offers = index.get(combo)
    if (!offers) {
      offers = new Map()
      index.set(combo, offers)
    }
    offers.set(offer.seconds ?? 0, {...offers.get(offer.seconds??0),...offer})
  }
  return index
}

type OfficialPriceLine = {
  amount: number
  official?: Offer
  combo?:Combination
  resolution?: string
  seconds?: number
}

function priceLineKey(line: OfficialPriceLine): string {
  return JSON.stringify([line.amount, line.official?.amount, line.official?.discount,line.official?.examples,line.official?.unavailable,line.official?.mismatch,line.combo?.price,line.seconds])
}

export function officialPriceLines(row: UserRow, side: 'no' | 'ref', index: OfferLookup): OfficialPriceLine[] {
  if (!index.size || !row[side]) return []
  const stages = row.steps ?? [row]
  const lines: OfficialPriceLine[] = []
  for (const stage of stages) {
    const byResolution = (stage.variants ?? [stage]).flatMap(variant => variant[side] ?? [])
      .sort((a, b) => resolutionOrder(a.resolution, b.resolution))
      .map(combo => {
        const offers = index.get(combo)
        const seconds = combo.seconds.values?.length ? combo.seconds.values : [0]
        const quotes: OfficialPriceLine[] = seconds.map(second => ({
          amount: combo.price.amount,
          official: offers?.get(second),combo,
          resolution: combo.resolution,
          seconds: 's' in stage ? stage.s : undefined,
        }))
        const first = quotes[0]
        return quotes.every(line => priceLineKey(line) === priceLineKey(first))
          ? [first]
          : quotes.map((line, i) => ({ ...line, seconds: seconds[i] || undefined }))
      })
    const first = byResolution[0]
    if (!first) continue
    const equivalent = byResolution.every(group => group.length === first.length && group.every((line, i) => priceLineKey(line) === priceLineKey(first[i])))
    lines.push(...(equivalent ? first.map(line => ({ ...line, resolution: undefined })) : byResolution.flat()))
  }
  return lines.some(line => line.official) ? lines : []
}

function compactDecimal(value: number): string {
  const [mantissa, exponent] = value.toExponential(2).split('e')
  return `${Number(mantissa)}e${exponent}`
}

export function formatOfficialAmount(amount: number): string {
  return amount < 1e-6 || amount >= 1e7 ? `¥${compactDecimal(amount)}` : formatVideoPrice(amount)
}

export function officialDiscountLabel(discount: number): { key: string; value: string } {
  if (discount === 0) return { key: 'officialFold', value: '0' }
  if (discount < 0.1) return { key: 'officialFold', value: '<0.1' }
  if (discount >= 1e7) return { key: 'officialMultiple', value: compactDecimal(discount / 10) }
  const roundedText = new Intl.NumberFormat('en-US', { minimumFractionDigits: 1, maximumFractionDigits: 1, useGrouping: false }).format(discount)
  const rounded = Number(roundedText)
  if (discount > 10) {
    return { key: 'officialMultiple', value: new Intl.NumberFormat('en-US', { maximumFractionDigits: 2, useGrouping: false }).format(rounded / 10) }
  }
  return { key: 'officialFold', value: roundedText }
}
