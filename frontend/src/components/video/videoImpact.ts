import { onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'

type Fields = Record<string, unknown>
function fields(value: unknown): Fields {
 return value && typeof value==='object' ? value as Fields : {}
}

// Match the account editor's order-independent JSONB comparison.
export const headerSignature = (value: unknown) => value && typeof value === 'object' && !Array.isArray(value)
    ? JSON.stringify(Object.entries(value).sort(([a], [b]) => a.localeCompare(b)))
    : JSON.stringify(value)
function routeHeaders(c:Fields){
 if(!c.header_override_enabled)return '{}'
 return headerSignature(Object.fromEntries(Object.entries(fields(c.header_overrides)).filter(([name])=>!/^((x-)?idempotency-key)$/i.test(name))))
}

// Compare only fields used by videoRelayEvidenceBinding. Never put the
// credential objects themselves in a reactive dialog, translation or log.
export function videoImpact(before:Fields, after:Fields, oldGroups:number[], newGroups:number[]) {
 const left=fields(before.openai_videos), right=fields(after.openai_videos)
 if(!Object.keys(left).length&&!Object.keys(right).length)return
 const groupIDs=[...new Set([...oldGroups,...newGroups])]
 const changedGroups=groupIDs.some(id=>!oldGroups.includes(id)||!newGroups.includes(id))
 const mapping=(c:Fields)=>fields(c.model_mapping)
 const local=(c:Fields)=>Object.fromEntries(['resolutions','min_seconds','max_seconds','default_seconds','allowed_seconds','models_by_seconds','reference_format','reference_limits','reference_upstream_limits','status_identity'].filter(k=>c[k]!==undefined).map(k=>[k,c[k]]))
 const overrides=(v:Fields)=>fields(v.model_overrides)
 const spec=(v:Fields)=>[local(v),Object.entries(overrides(v)).map(([id,row])=>[id,local(fields(row))]).filter(([,row])=>Object.keys(row).length)]
 const risk=routeHeaders(before)!==routeHeaders(after)||['base_url','api_key','api_protocol','openai_capabilities','model_mapping'].some(k=>JSON.stringify(before[k])!==JSON.stringify(after[k]))||JSON.stringify(spec(left))!==JSON.stringify(spec(right))
 if(!risk&&!changedGroups)return
 return {risk,groupIDs,models:[...new Set([...Object.keys(mapping(before)),...Object.keys(mapping(after)),...Object.keys(overrides(left)),...Object.keys(overrides(right))])]}
}

export function useVideoImpact(){
 const {t}=useI18n()
 const impactMessage=ref('')
 let resolve:((answer:boolean)=>void)|undefined
 function finishImpact(answer:boolean){
  impactMessage.value=''
  resolve?.(answer)
  resolve=undefined
 }
 onBeforeUnmount(()=>finishImpact(false))
 function askImpact(models:string[],groups:string[],risk=true){
  finishImpact(false)
  impactMessage.value=[t(risk?'videoSpecs.impactWarning':'videoSpecs.impactGroupChange'),
   t('videoSpecs.impactModels')+' '+([...new Set(models)].filter(Boolean).join(', ')||'—'),
   t('videoSpecs.impactGroups')+' '+(groups.join(', ')||'—'),t('videoSpecs.impactUnknown')].join(' · ')
  return new Promise<boolean>(done=>{resolve=done})
 }
 return {impactMessage,finishImpact,askImpact}
}
