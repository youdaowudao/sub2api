import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import DashboardModelCard from '../DashboardModelCard.vue'
import type { ModelStat } from '@/types'
vi.mock('vue-i18n',async()=>({...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),useI18n:()=>({t:(key:string)=>key})}))
const model=(i:number,tokens:number):ModelStat=>({model:'model-'+i,requests:1,total_tokens:tokens,input_tokens:0,output_tokens:0,cache_creation_tokens:0,cache_read_tokens:0,cost:.2,actual_cost:.1})
describe('dashboard model card',()=>{
  it('retains requests and costs even when all token values are zero',()=>{
    const w=mount(DashboardModelCard,{props:{models:[model(1,0)],loading:false,error:false},global:{stubs:{RouterLink:true,Icon:true}}})
    expect(w.findAll('.model-arc')).toHaveLength(0)
    expect(w.get('tbody').text()).toContain('model-1')
    expect(w.get('tbody').text()).toContain('¥0.10')
    expect(w.text()).toContain('dashboard.noDataAvailable')
    w.unmount()
  })
  it('cycles the distinct light and dark palettes and leaves zero-token models out of the ring',()=>{
    const w=mount(DashboardModelCard,{props:{models:Array.from({length:10},(_,i)=>model(i,i===0?0:100)),loading:false,error:false},global:{stubs:{RouterLink:true,Icon:true}}})
    const dots=w.findAll('.model-dot').map(x=>x.element as HTMLElement)
    expect(dots).toHaveLength(10)
    expect(w.findAll('.model-arc')).toHaveLength(9)
    expect(dots[0].style.getPropertyValue('--model-light')).toEqual(dots[5].style.getPropertyValue('--model-light'))
    expect(dots[0].style.getPropertyValue('--model-dark')).toEqual(dots[8].style.getPropertyValue('--model-dark'))
    w.unmount()
  })
})
