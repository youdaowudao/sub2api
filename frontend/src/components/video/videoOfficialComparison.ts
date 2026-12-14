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
  if(draft.unavailable)return !draft.examples
 if(draft.examples){
  const slot=key?.split('/')
  const seen=new Set<string>()
  return draft.examples.length>0&&draft.examples.every(e=>{
   if(slot && (e.output_seconds<Number(slot[1])||e.output_seconds>Number(slot[2])||(e.reference_seconds>0)!==(slot[5]==='reference_seconds'))) return false
   const key=JSON.stringify([e.output_seconds,e.reference_seconds,e.aspect_ratio||''])
   if(seen.has(key))return false
   seen.add(key)
   return Number.isInteger(e.output_seconds)&&e.output_seconds>0&&Number.isFinite(e.reference_seconds)&&e.reference_seconds>=0&&Number.isFinite(e.amount)&&e.amount>0&&(!e.aspect_ratio||/^[1-9]\d*:[1-9]\d*$/.test(e.aspect_ratio))
  })
 }
 if (draft.amount === '' && draft.discount === '') return true
  const amount = decimalInput(draft.amount)
  const discount = decimalInput(draft.discount)
  return Number.isFinite(amount) && amount > 0 && Number.isFinite(discount) && discount >= 0
}

export function officialDraftChanges(drafts: Record<string, OfficialDraft>, saved?: Record<string, VideoOfficialComparison>) {
  const changes: Record<string, VideoOfficialComparison | null> = {}
  for (const [key, draft] of Object.entries(drafts)) {
    if (!validOfficialDraft(draft,key)) continue
    const before = saved?.[key]
    if(draft.unavailable){
      if(!before?.unavailable)changes[key]={unavailable:true}
    } else if(draft.examples){
      if(JSON.stringify(draft.examples)!==JSON.stringify(before?.examples))changes[key]={examples:draft.examples}
    } else if (draft.amount === '') {
      if (before) changes[key] = null
    } else {
      const amount = decimalInput(draft.amount)
      const discount = decimalInput(draft.discount)
      if (amount !== before?.amount || discount !== before?.discount) changes[key] = { amount, discount }
    }
  }
  return changes
}

function decimalParts(value: number) {
  const [digits, exponent = '0'] = value.toString().split('e')
  const [whole, fraction = ''] = digits.split('.')
  return { digits: BigInt(whole + fraction), exponent: Number(exponent) - fraction.length }
}

export function officialDraftDiscountMismatch(price: number, draft: OfficialDraft): boolean {
  if (draft.amount === '' || !validOfficialDraft(draft) || !Number.isFinite(price) || price < 0) return false
  const discount = decimalInput(draft.discount)
  if (price === 0 || discount === 0) return price !== 0 || discount !== 0
  // Compare the same decimal values the server reads from JSON, including ties.
  const parts = [price, decimalInput(draft.amount), discount, 1].map(decimalParts)
  const scale = Math.min(...parts.map(part => part.exponent))
  const [site, official, entered, one] = parts.map(part => part.digits * 10n ** BigInt(part.exponent - scale))
  const actualBelowTenth = site * 100n < official
  const enteredBelowTenth = entered * 10n < one
  if (actualBelowTenth || enteredBelowTenth) return actualBelowTenth !== enteredBelowTenth
  const round = (numerator: bigint, denominator: bigint) => (2n * numerator + denominator) / (2n * denominator)
  return round(site * 100n, official) !== round(entered * 10n, one)
}

export type Offer = Partial<VideoOfficialOffer> & Partial<VideoOfficialContext>
type OfferLookup = Map<Combination, Map<number, Offer>>

// Keep decimal inputs exact until the display rounding step.
export function exampleQuote(combo:Combination, e:VideoOfficialExample){
 const amounts=[combo.price.amount,combo.price.unit==='per_item'?1:e.output_seconds,combo.price.reference_price_per_second??0,e.reference_seconds,e.amount,1].map(decimalParts)
 const scale=Math.min(...amounts.map(a=>a.exponent))
 const [base,count,ref,seconds,price,one]=amounts.map(a=>a.digits*10n**BigInt(a.exponent-scale))
 const n=base*count+ref*seconds,d=price*one
 const amount=Number(String(n)+'e'+(scale*2))
 const discount=n>0n&&100n*n<d?0.01:Number((200n*n+d)/(2n*d))/10
 return {amount,discount}
}

function exampleApplies(c:Combination,e:VideoOfficialExample){
 if(e.amount<=0||c.required_aspect_ratios?.length&&!c.required_aspect_ratios.includes(e.aspect_ratio??''))return false
 if(!e.reference_seconds)return true
 const r=c.references, limits=r.upstream_duration_limits
 if(!limits||r.max_videos==null||c.price.reference_price_per_second==null)return false
 const count=Math.min(r.max_videos,r.max_total??r.max_videos)
 if(count<=0 || count>10)return false
 if(limits.video_total_le_output&&e.reference_seconds>e.output_seconds)return false
 if(limits.video_total_max_seconds!=null&&e.reference_seconds>limits.video_total_max_seconds)return false
 if(limits.video_max_seconds!=null){
  const a=decimalParts(e.reference_seconds),b=decimalParts(limits.video_max_seconds)
  const scale=Math.min(a.exponent,b.exponent)
  return a.digits*10n**BigInt(a.exponent-scale)<=BigInt(count)*b.digits*10n**BigInt(b.exponent-scale)
 }
 return !!limits.video_total_le_output || limits.video_total_max_seconds!=null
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
   const examples=v.examples.filter(e=>exampleApplies(c,e)).map(e=>({...e,discount:exampleQuote(c,e).discount}))
   if(examples.length)model.official_contexts.push({...pos,examples})
  }else if(v.amount!=null&&v.discount!=null&&validOfficialDraft(draftFor(v))){
   model.official_comparisons.push({...pos,amount:v.amount,discount:officialDraftDiscountMismatch(c.price.amount,draftFor(v))?undefined:v.discount})
  }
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
    offers.set(offer.seconds ?? 0, offer)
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
  return JSON.stringify([line.amount, line.official?.amount, line.official?.discount,line.official?.examples,line.official?.unavailable,line.combo?.price,line.seconds])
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
