import type { VideoCatalogModel, VideoOfficialComparison, VideoOfficialOffer } from '@/api/videoModels'
import { formatVideoPrice, resolutionOrder, type Combination, type UserRow } from './videoSpecDisplay'

export type OfficialDraft = { amount: string; discount: string }

function decimalInput(value: string): number {
  return /^(?:\d+(?:\.\d*)?|\.\d+)(?:e[+-]?\d+)?$/i.test(value) ? Number(value) : NaN
}

export function validOfficialDraft(draft: OfficialDraft): boolean {
  if (draft.amount === '' && draft.discount === '') return true
  const amount = decimalInput(draft.amount)
  const discount = decimalInput(draft.discount)
  return Number.isFinite(amount) && amount > 0 && Number.isFinite(discount) && discount >= 0
}

export function officialDraftChanges(drafts: Record<string, OfficialDraft>, saved?: Record<string, VideoOfficialComparison>) {
  const changes: Record<string, VideoOfficialComparison | null> = {}
  for (const [key, draft] of Object.entries(drafts)) {
    if (!validOfficialDraft(draft)) continue
    const before = saved?.[key]
    if (draft.amount === '') {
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

type OfferLookup = Map<Combination, Map<number, VideoOfficialOffer>>

export function indexOfficialOffers(model: VideoCatalogModel): OfferLookup {
  const index: OfferLookup = new Map()
  for (const offer of model.official_comparisons ?? []) {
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
  official?: VideoOfficialOffer
  resolution?: string
  seconds?: number
}

function priceLineKey(line: OfficialPriceLine): string {
  return JSON.stringify([line.amount, line.official?.amount, line.official?.discount, line.seconds])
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
          official: offers?.get(second),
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
