// Additional scenarios for video-relay-browser-check.mjs. Reuse the same
// loopback server, session bootstrap, Chrome profile lifecycle and CDP helpers.
import assert from 'node:assert/strict'
import { createHash } from 'node:crypto'
import { execFileSync } from 'node:child_process'
import { readFile, writeFile } from 'node:fs/promises'
import { join } from 'node:path'

const iso = ms => new Date(ms).toISOString()
const digest = data => createHash('sha256').update(data).digest('hex')
const proxies = [7, 8].map(id => ({id, name:'Route-'+id, protocol:'http', host:'fixture.invalid', port:8000+id, status:'active'}))
const coverage = [
  {kind:'whitelist_pause', platform:'*', account_type:'apikey', requires_proxy:false, mode:'saved'},
  {kind:'model_transient', platform:'openai', account_type:'apikey', requires_proxy:false, mode:'active'},
  {kind:'proxy_stream', platform:'openai', account_type:'apikey', requires_proxy:true, mode:'active'}
]

function sample(f, items) {
  const now = Date.now()
  const data = {scope:'instance', available:true, collected_at:iso(now), coverage, by_account:{}}
  let remaining = 1000
  for (const [i, row] of items.entries()) {
    if (f.shape === 'empty' || (f.shape !== 'full' && i > 1)) continue
    const paused = {kind:'whitelist_pause', state:'paused', model:'gpt-5-mini'}
    const last = iso(now - 120000)
    const observed = {kind:'model_transient', state:'observe', model:'gpt-5-mini', failure_count:2+f.reads.length, last_failure_at:last, observe_until:iso(now+1680000)}
    const active = {kind:'proxy_stream', state:'active', proxy_id:row.proxy_id, failure_count:2, last_failure_at:last, until:iso(now+480000)}
    let details = [active,observed]
    if (f.shape === 'full') {
      details = [paused,active,...Array.from({length:10},(_,j)=>({...observed,model:'model-'+j+'a'.repeat(490)}))]
    } else if (f.shape === 'whitelist') details = [paused]
    else if (f.shape === 'restored' || (f.shape === 'cleared' && !i)) continue
    const n = Math.min(10, Math.floor(1000 / items.length), details.length, remaining)
    remaining -= n
    const saved = Number(details[0] === paused)
    const runtime = details.includes(active)
    data.by_account[row.id] = {whitelist_count:saved, active_count:Number(runtime), observe_count:details.length-saved-Number(runtime),
      total_count:details.length, items:details.slice(0,n), next_change_at:runtime ? active.until : undefined}
    if (!i && runtime) f.lastFailure = last
  }
  return data
}

function history(f, p) {
  const at = Date.parse(f.stats.window_start)+1000
  const rows = [
    [701,'network',502], [702,'upstream',200], [703,'upstream',429,{is_business_limited:true}],
    [704,'request',400,{error_owner:'client'}], [705,'network',502,{group_id:12}],
    [706,'network',502,{account_id:22}], [707,'network',502,{created_at:f.stats.window_end}]
  ].map(([id,phase,code,override])=>({
    id, representative_id:id, account_id:21, group_id:11, model:'gpt-5-mini', request_id:'case-'+id,
    error_owner:'provider', error_phase:phase, error_message:'sample-'+id, error_type:'upstream_error',
    status_code:code, client_status_code:code, upstream_status_code:503, created_at:iso(at+id),
    first_at:iso(at+id), last_at:iso(at+id), count:1, is_request_error:code>=400, is_upstream_error:phase==='upstream',
    ...override
  }))
  const items = rows.filter(r=>String(r.account_id)===p.account_id && (!p.group_id || String(r.group_id)===p.group_id) &&
    r.error_owner===p.error_owner && (p.view!=='errors'||!r.is_business_limited) &&
    Date.parse(p.start_time)<=Date.parse(r.created_at) && Date.parse(r.created_at)<Date.parse(p.end_time))
  f.history.push({p, ids:items.map(r=>r.id)})
  return {items,total:items.length,total_records:items.length,page:1,page_size:10,window_start:p.start_time,window_end:p.end_time}
}

export function accountFixture({account,group,settings,mode,evidence}) {
  const base = {...account,name:'Fixture 21',proxy_id:7,proxy:proxies[0],groups:[group],
    credentials:{base_url:account.credentials.base_url,model_mapping:{'gpt-5-mini':'gpt-5-mini'},openai_capabilities:['chat_completions']}}
  Object.assign(settings,{table_default_page_size:20,table_page_size_options:[20,100,1000],ops_monitoring_enabled:true})
  Object.assign(evidence,{mode,reads:[],history:[],requests:[],checks:[]})
  const f = {mode,settings,shape:'sparse',row:structuredClone(base),reads:evidence.reads,history:evidence.history,evidence,
    reset(){f.row=structuredClone(base)}, tests:0, edits:0, restores:0,
    async respond(url,req,res) {
      const path = url.pathname.slice('/api/v1/admin/'.length)
      const p = Object.fromEntries(url.searchParams)
      evidence.requests.push([req.method,url.pathname])
      if (!url.pathname.startsWith('/api/v1/admin/')) return false
      let data
      if (path === 'settings/email-templates' && req.method === 'GET') {
        data = {events:[],locales:['zh','en'],placeholders:[]}
      } else if (f.rules && path === 'settings/openai-403-policy' && req.method === 'PUT') {
        let payload = ''
        for await (const chunk of req) payload += chunk
        f.policyRequest = JSON.parse(payload)
        data = {...f.rules.openai_403, mode:f.policyRequest.mode, revision:f.rules.openai_403.revision + 1}
      } else if (path === 'accounts') {
        const size=Number(p.page_size)
        const total=settings.table_default_page_size
        const start=(Number(p.page||1)-1)*size
        const rows=Array.from({length:total},(_,i)=>({
          ...f.row,id:21+i,name:i?'Fixture '+(21+i):f.row.name,
          ...(f.shape==='full' && !i ? {rate_limit_reset_at:iso(Date.now()+180000)} : {}),
          ...(f.shape==='full' && i===2 ? {overload_until:iso(Date.now()+180000)} : {}),
          ...(f.shape==='full' && i===3 ? {temp_unschedulable_until:iso(Date.now()+180000)} : {}),
          ...(f.shape==='full' && i===1 ? {extra:{
            model_rate_limits:{'old-limit':{rate_limit_reset_at:iso(Date.now()+120000)}},
            auto_http_cooldowns:{slot:{model:'old-cooldown',group_id:11,route:'responses',until:iso(Date.now()+60000)}}
          }} : {}),
          ...(f.shape==='whitelist'||f.shape==='restored'?{platform:'gemini',proxy_id:null,proxy:null}: {})
        })).slice(start,start+size)
        data={items:rows,total,page:Number(p.page||1),page_size:size,pages:Math.ceil(total/size)}
        const before=Buffer.byteLength(JSON.stringify(data))
        if(p.include_avoidance==='1') data.avoidance_snapshot=sample(f,rows)
        const bytes=Buffer.byteLength(JSON.stringify(data))
        f.reads.push({size,shape:f.shape,count:rows.length,projection:p.include_avoidance,bytes,delta:bytes-before,sample:data.avoidance_snapshot?.collected_at})
      } else if(path==='accounts/21' && req.method==='GET') data=f.row
      else if(path==='accounts/21' && req.method==='PUT') {
        let raw=''; for await(const chunk of req) raw+=chunk
        const update=JSON.parse(raw)
        f.row={...f.row,...update,credentials:{...f.row.credentials,...update.credentials},updated_at:iso(Date.now())}
        // The edit form sends zero to clear an override. The server returns nil.
        if (update.load_factor===0) f.row.load_factor=null
        f.row.proxy=proxies.find(x=>x.id===f.row.proxy_id)
        f.edits++
        data=f.row
      } else if (path==='accounts/21/models') data=[{id:'gpt-5-mini',name:'gpt-5-mini',display_name:'gpt-5-mini',type:'model'}]
      else if(path==='accounts/21/test' && req.method==='POST') {
        let raw=''; for await(const chunk of req) raw+=chunk
        f.testInput=JSON.parse(raw)
        f.tests++
        res.setHeader('content-type','text/event-stream')
        for(const event of [{type:'test_start',model:'gpt-5-mini'},{type:'content',text:'fixture reply'},{type:'test_complete',success:true}]) res.write('data: '+JSON.stringify(event)+'\n\n')
        res.end()
        return true
      } else if (path==='accounts/21/recover-state' && req.method==='POST') {
        f.restores++
        f.row.rate_limit_reset_at=null
        data=f.row
      } else if (path==='proxies/all') data=proxies
      else if (path==='usage/cache-hit-rate' && p.dimension==='account') {
        const end=Date.now()
        f.stats={start_date:p.start_date,end_date:p.end_date,group_id:Number(p.group_id||0),window_start:p.start_time||iso(end-1800000),window_end:p.end_time||iso(end)}
        data={stats_window:f.stats,stats:{21:{requests:3,tokens:40,cost:1,standard_cost:1,user_cost:1,
          ...(p.include_upstream_errors==='1' && settings.ops_monitoring_enabled ? {upstream_errors:2}:{})}}}
      } else if (path==='ops/error-records') data=history(f,p)
      else return false
      res.setHeader('content-type','application/json')
      res.end(JSON.stringify({code:0,message:'ok',data}))
      return true
    }}
  return f
}

export async function checkAccountAvoidance({fixture:f,send,evaluate,navigate,click,setInput,until,sleep,dist,output}) {
  const e=f.evidence, candidate=f.mode==='candidate'
  const baseline=candidate && JSON.parse(await readFile(join(output,'../baseline/result.json'),'utf8'))
  e.source=execFileSync('git',['rev-parse','HEAD'],{cwd:dist,encoding:'utf8'}).trim()
  e.root=dist
  e.index=digest(await readFile(join(dist,'index.html')))
  if(candidate) {
    assert(baseline.passed && baseline.mode==='baseline')
    assert.notEqual(e.source,baseline.source)
    assert.notEqual(e.index,baseline.index)
  }
  const selector='[data-testid="account-edit"]'
  const marker='[data-avoidance="21"]', more='[data-account-more="21"]'
  const panel='#account-avoidance'
  const wait=(expression,message)=>until(()=>evaluate(expression),message)
  const q=selector=>'document.querySelector('+JSON.stringify(selector)+')'
  const has=(selector,text)=>wait(q(selector)+'?.textContent.includes('+JSON.stringify(text)+')','missing '+text+' on '+selector)
  const shot=async name=>{
    const {data}=await send('Page.captureScreenshot',{format:'png'})
    await writeFile(join(output,name+'.png'),Buffer.from(data,'base64'))
  }
  const esc=async()=>{
    await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27})
    await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Escape',code:'Escape',windowsVirtualKeyCode:27})
    await wait('!'+q(panel),'popover did not close')
  }
  async function byText(css,text,exact=true) {
    const code='[...document.querySelectorAll('+JSON.stringify(css)+')].find(el=>el.getClientRects().length&&!el.disabled&&el.textContent.trim()'+(exact?'===':' .includes(')+JSON.stringify(text)+(exact?'':')')+')'
    await wait('!!'+code,'missing control '+text)
    await evaluate(code+'.click()')
  }
  async function load({size=20,width=0,theme='light',mobile=false,shape='sparse',group=false,ops=true}={}) {
    f.settings.table_default_page_size=size
    f.settings.ops_monitoring_enabled=ops
    f.shape=shape
    const before=f.reads.length
    await send('Emulation.setDeviceMetricsOverride',{width:mobile?390:1680,height:mobile?844:1050,deviceScaleFactor:1,mobile})
    await send('Emulation.setTouchEmulationEnabled',{enabled:mobile})
    const prefs={'account-table-sort-v2':JSON.stringify({key:'name',order:'asc'}),sub2api_locale:'zh',theme,ops_monitoring_enabled_cached:String(ops)}
    if(width) prefs['admin-table-layout:1:accounts:widths']=JSON.stringify({status:width})
    const init=await send('Page.addScriptToEvaluateOnNewDocument',{source:
      'for(const k of Object.keys(localStorage)) if(!["auth_token","auth_user","admin_guide_1_admin_v4_interactive"].includes(k)) localStorage.removeItem(k);'+
      'Object.assign(localStorage,'+JSON.stringify(prefs)+');window.__tasks=[];new PerformanceObserver(l=>window.__tasks.push(...l.getEntries().map(x=>[x.startTime,x.duration]))).observe({type:"longtask"})'})
    try {
      await navigate('/admin/accounts'+(group?'?group_id=11':''),selector)
      await sleep(450)
      const calls=f.reads.slice(before)
      assert.equal(calls.length,1,'unexpected list request count '+JSON.stringify(calls))
      assert.equal(calls[0].size,size)
      assert.equal(calls[0].count,size)
      assert.equal(calls[0].projection,candidate?'1':undefined)
      if(!e.scripts) {
        const paths=await evaluate('[...document.scripts].filter(s=>s.src).map(s=>new URL(s.src).pathname)')
        assert(paths.length)
        e.scripts=await Promise.all(paths.map(async path=>[path,digest(await readFile(join(dist,path)))]))
        if(candidate) assert.notDeepEqual(e.scripts,baseline.scripts)
      }
    } finally {await send('Page.removeScriptToEvaluateOnNewDocument',{identifier:init.identifier})}
  }
  // Small non-virtual lists can scroll with the page instead of the table.
  const scrollBox=`(()=>{
    for(let el=document.querySelector('.accounts-table.table-wrapper');el;el=el.parentElement) {
      if(el.scrollHeight>el.clientHeight+1 && ['auto','scroll'].includes(getComputedStyle(el).overflowY)) return el
    }
    return document.scrollingElement
  })()`
  async function compare(size,width,shape) {
    await load({size,width,shape})
    const key=[size,width,shape].join('-')
    const readCount=f.reads.length
    const metrics=await evaluate(`(async()=>{
      const wrap=document.querySelector('.accounts-table.table-wrapper')
      const row=document.querySelector('[data-testid="account-edit"]').closest('tr')
      const header=wrap.querySelector('thead th[data-col-key="status"]')
      if(!header)throw Error('status column missing '+wrap.querySelector('thead').innerText)
      const td=row.cells[header.cellIndex]
      td.scrollIntoView({block:'nearest',inline:'center'})
      const rect=td.getBoundingClientRect()
      const clipped=[...td.querySelectorAll('button,button span,.badge')].some(el=>{
        const r=el.getBoundingClientRect()
        return r.width && (r.right>rect.right+1 || r.left<rect.left-1)
      })
      const result={row:row.offsetHeight,width:td.offsetWidth,status:td.innerText,clipped,scrollHeight:wrap.scrollHeight,visible:wrap.querySelectorAll('tbody tr').length}
      if (${shape==='full'}) {
        result.coexist=[23,24].map(id=>{
          const tr=wrap.querySelector('tr[data-row-id="'+id+'"]')
          const cell=tr.cells[header.cellIndex]
          return {id,row:tr.offsetHeight,status:cell.innerText}
        })
      }
      const frame=()=>new Promise(done=>requestAnimationFrame(done))
      const rows=()=>[...wrap.querySelectorAll('tbody tr[data-row-id]')].map(tr=>({
        id:tr.dataset.rowId,height:tr.getBoundingClientRect().height,locked:tr.hasAttribute('data-admin-row-size')
      }))
      async function settle(start) {
        const before=rows()
        await new Promise(done=>setTimeout(done,300))
        await frame();await frame()
        const after=rows(),end=performance.now()
        // Give the existing long-task observer time to deliver the last task
        // before dividing the traces into scrolling and stopped segments.
        await new Promise(done=>setTimeout(done,0))
        return {ms:end-start,before,after,tasks:window.__tasks.filter(t=>t[0]>=start&&t[0]<end)}
      }
      await frame()
      const start=performance.now()
      const scroller=${scrollBox}
      result.travel=0
      for(let i=0;i<30;i++) {
        scroller.scrollTop=(scroller.scrollHeight-scroller.clientHeight)*(i%2)
        await frame();await frame()
        result.travel=Math.max(result.travel,scroller.scrollTop)
      }
      scroller.scrollTop=0
      await frame();await frame()
      const jumpEnd=performance.now()
      result.ms=jumpEnd-start
      result.stop=await settle(jumpEnd)
      result.tasks=window.__tasks.filter(t=>t[0]>=start&&t[0]<jumpEnd)
      result.bootTasks=window.__tasks.filter(t=>t[0]<start)
      return result
    })()`)
    if(size===100 && shape==='full') {
      // Two animation frames per step impose a wall-clock floor even when
      // there is little work. Measure actual main-thread task time separately.
      await send('Performance.enable')
      const taskTime=async()=>{
        const {metrics}=await send('Performance.getMetrics')
        const seconds=metrics.find(item=>item.name==='TaskDuration')?.value
        assert(Number.isFinite(seconds),'CDP TaskDuration was unavailable')
        return seconds*1000
      }
      try {
        const before=await taskTime()
        const interval=await evaluate(`(async()=>{
          const w=${scrollBox},frame=()=>new Promise(done=>requestAnimationFrame(done)),start=performance.now()
          for(let i=0;i<30;i++) {
            w.scrollTop=Math.min(w.scrollHeight-w.clientHeight,(i+1)*80)
            await frame();await frame()
          }
          return {start,end:performance.now()}
        })()`)
        const afterScroll=await taskTime()
        const stop=await evaluate(`(async()=>{
          const frame=()=>new Promise(done=>requestAnimationFrame(done))
          const rows=()=>[...document.querySelectorAll('.accounts-table.table-wrapper tbody tr[data-row-id]')].map(tr=>({
            id:tr.dataset.rowId,height:tr.getBoundingClientRect().height,locked:tr.hasAttribute('data-admin-row-size')
          }))
          const start=${interval.end},before=rows()
          await new Promise(done=>setTimeout(done,300))
          await frame();await frame()
          const after=rows(),end=performance.now()
          await new Promise(done=>setTimeout(done,0))
          return {ms:end-start,before,after,tasks:window.__tasks.filter(t=>t[0]>=start&&t[0]<end),
            scrollTasks:window.__tasks.filter(t=>t[0]>=${interval.start}&&t[0]<start)}
        })()`)
        const afterStop=await taskTime()
        const {scrollTasks,...stopped}=stop
        metrics.continuous={ms:interval.end-interval.start,taskMs:afterScroll-before,tasks:scrollTasks,
          stop:{...stopped,taskMs:afterStop-afterScroll}}
      } finally {await send('Performance.disable')}
    }
    e.checks.push({key,...metrics})
    assert(metrics.travel>0,'list did not scroll '+key)
    assert.equal(f.reads.length,readCount)
    if(width) assert(Math.abs(metrics.width-width)<=1,'status width '+metrics.width+' expected '+width)
    if(size>50) assert(metrics.visible<size,'not virtualized')
    if(size===20 || size===1000 && width===140) await shot(key)
    if(candidate) {
      const prev=baseline.checks.find(r=>r.key===key)
      assert(prev)
      if (width && size>50) for (const segment of [metrics.stop,metrics.continuous?.stop].filter(Boolean)) {
        segment.unlockedBefore=segment.before.filter(row=>!row.locked).length
        const before=new Map(segment.before.map(row=>[row.id,row.height]))
        const common=segment.after.filter(row=>before.has(row.id))
        assert(common.length>0,'no shared visible rows after scrolling stopped '+key)
        assert(segment.after.every(row=>row.locked),'visible rows were not locked after scrolling stopped '+key)
        for(const row of common) assert.equal(row.height,before.get(row.id),'row height changed when scrolling stopped '+key+' '+row.id)
      }
      assert(metrics.row<=prev.row+8,'first row grew '+JSON.stringify({key,metrics,prev}))
      if(width!==48 && shape==='full') {
        for(const [i,label] of ['过载中','临时不可调度'].entries()) {
          const sample=metrics.coexist[i]
          assert([label,'白名单暂停','回避'].every(text=>sample.status.includes(text)),JSON.stringify(sample))
          assert(sample.row<=prev.coexist[i].row+8,'coexisting row grew '+JSON.stringify({key,sample,old:prev.coexist[i]}))
        }
        assert(!metrics.clipped && ['429','限流中','白名单暂停','回避'].every(label=>metrics.status.includes(label)),JSON.stringify(metrics))
      }
      // The same virtual scroll can incur long tasks with the old table too.
      // Compare every frame sequence, retaining both complete traces for attribution.
      if(metrics.tasks.length && !prev.tasks.length) {
        const repeat=await evaluate(`(async()=>{
          const w=${scrollBox},start=performance.now()
          for(let i=0;i<30;i++){w.scrollTop=(w.scrollHeight-w.clientHeight)*(i%2);await new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)))}
          w.scrollTop=0;const end=performance.now()
          await new Promise(r=>setTimeout(r,300));await new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)))
          return window.__tasks.filter(t=>t[0]>=start&&t[0]<end)
        })()`)
        metrics.repeat=repeat
        e.checks.at(-1).repeat=repeat
        assert(!repeat.length,'new reproducible scroll long task '+key+' '+JSON.stringify(repeat))
      }
    }
  }
  // Each scenario navigates afresh. Keep independent evidence on a failed run.
  e.failures=[]
  async function scenario(name,run) {
    try { await run() }
    catch(error) {
      await shot('failure-'+name)
      const page=await evaluate('({path:location.pathname,text:document.body.innerText.slice(-1600)})')
      e.failures.push({name,error:String(error),page})
      console.error(name,error,page,e.reads.at(-1),e.history.at(-1))
    }
  }
  await scenario('matrix',async()=>{
    for(const size of [20,100,1000]) for(const width of [0,140,48]) {
      for(const shape of ['empty','sparse','full']) await compare(size,width,shape)
    }
  })
  if(candidate && e.checks.length===baseline.checks.length) {
    const pairs=e.checks.filter(row=>Number(row.key.split('-')[0])>50)
      .map(row=>({row,base:baseline.checks.find(old=>old.key===row.key)}))
    const median=values=>{
      const sorted=[...values].sort((a,b)=>a-b),mid=Math.floor(sorted.length/2)
      return sorted.length%2?sorted[mid]:(sorted[mid-1]+sorted[mid])/2
    }
    const frameFloorMs=median(baseline.checks.filter(row=>Number(row.key.split('-')[0])===20).map(row=>row.ms))
    const compareGroup=(fixed,metric='jump')=>{
      const continuous=metric==='continuousTask'||metric==='continuousElapsed'
      const group=pairs.filter(({row})=>(Number(row.key.split('-')[1])>0)===fixed && (!continuous||row.continuous))
      const ratios=group.flatMap(({row,base})=>{
        if(metric==='continuousTask') return row.continuous.taskMs/base.continuous.taskMs
        if(metric==='continuousElapsed') return row.continuous.ms/base.continuous.ms
        if(metric==='jumpWithoutFloor') return base.ms>frameFloorMs?(row.ms-frameFloorMs)/(base.ms-frameFloorMs):[]
        return row.ms/base.ms
      }).filter(Number.isFinite)
      return ratios.length?median(ratios):null
    }
    e.performanceComparison={
      frameFloorMs,
      fixedJumpRatio:compareGroup(true),naturalJumpRatio:compareGroup(false),
      fixedJumpRatioWithoutFloor:compareGroup(true,'jumpWithoutFloor'),naturalJumpRatioWithoutFloor:compareGroup(false,'jumpWithoutFloor'),
      fixedContinuousTaskRatio:compareGroup(true,'continuousTask'),naturalContinuousTaskRatio:compareGroup(false,'continuousTask'),
      fixedContinuousElapsedRatio:compareGroup(true,'continuousElapsed'),naturalContinuousElapsedRatio:compareGroup(false,'continuousElapsed')
    }
    console.log('Administrator scroll comparison:',JSON.stringify(e.performanceComparison))
  }
  if (candidate) {
    const openMenu=async()=>{
      await click(more)
      await click('[data-testid="avoidance-menu"]')
      await wait('!!'+q(panel),'missing menu panel')
    }
    const refresh=async()=>{
      const before=f.reads.length
      await click('[data-testid="account-refresh-trigger"]')
      await click('[data-test="manual-refresh"]')
      await until(()=>f.reads.length>before,'no refresh')
      await sleep(250)
      assert.equal(f.reads.length,before+1)
    }
    await scenario('dark',async()=>{
      await load({width:140,shape:'full',theme:'dark'})
      await wait('document.documentElement.classList.contains("dark")','dark theme')
      const settingsReads = () => e.requests.filter(([,path]) => path === '/api/v1/admin/settings').length
      const beforePreview = settingsReads()
      const point=await evaluate('(()=>{const b='+q(marker)+';b.scrollIntoView({block:"center",inline:"center"});const r=b.getBoundingClientRect();return {x:r.left+6,y:r.top+5}})()')
      await send('Input.dispatchMouseEvent',{type:'mouseMoved',...point})
      await has(panel,'未列全')
      assert(await evaluate(q(marker)+'.contains(document.elementFromPoint('+point.x+','+point.y+'))'),'preview covered its trigger')
      await send('Input.dispatchMouseEvent',{type:'mousePressed',...point,button:'left',clickCount:1})
      await send('Input.dispatchMouseEvent',{type:'mouseReleased',...point,button:'left',clickCount:1})
      await send('Input.dispatchMouseEvent',{type:'mouseMoved',x:5,y:5})
      await sleep(300)
      assert.equal(await evaluate('document.querySelectorAll("#account-avoidance article").length'),10)
      await has(panel,'没有其他可用账号')
      await has(panel,'最近一次在')
      await has(panel,'与网关里的')
      assert.equal(await evaluate('document.querySelectorAll("[data-testid=avoidance-rules-note]").length'),1)
      assert.equal(await evaluate('location.pathname'),'/admin/accounts')
      assert.equal(settingsReads(),beforePreview)
      await shot('dark-pinned')
      await evaluate('document.querySelector(\'tr[data-row-id="40"]\').scrollIntoView({block:"end",inline:"nearest",behavior:"instant"})')
      await wait('(()=>{const a='+q(marker)+'.getBoundingClientRect(),b='+q(panel)+'.getBoundingClientRect();return a.bottom<0 && b.top>=15 && b.bottom<=innerHeight})()','pinned panel scrolled off screen')
      await evaluate(q(marker)+'.scrollIntoView({block:"center",inline:"center",behavior:"instant"})')
      await esc()
      assert.equal(await evaluate('document.activeElement.dataset.avoidance'),'21')
      await click('[data-avoidance="22"]')
      await has(panel,'未列全')
      assert(await evaluate(q('[data-avoidance="22"]')+'.closest("td").textContent.includes("old-cooldown")'))
      await esc()
    })
    await scenario('virtual',async()=>{
      await load({size:100})
      await click(marker)
      await has(panel,'Route-7')
      for(let i=0;i<2;i++) {
        await send('Input.dispatchKeyEvent',{type:'rawKeyDown',key:'Tab',code:'Tab',windowsVirtualKeyCode:9})
        await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Tab',code:'Tab',windowsVirtualKeyCode:9})
      }
      await wait('document.activeElement.dataset.testid==="avoidance-history"','Tab did not reach history')
      await evaluate('document.querySelector(".accounts-table.table-wrapper").scrollTop=35')
      await sleep(150)
      assert(await evaluate('(()=>{const a='+q(marker)+'.getBoundingClientRect(),b='+q(panel)+'.getBoundingClientRect();return Math.min(Math.abs(a.top-b.bottom-8),Math.abs(b.top-a.bottom-8))<2})()'),'lost anchor on scroll')
      await evaluate('(()=>{const box=document.querySelector(".accounts-table.table-wrapper");box.scrollTop=box.scrollHeight})()')
      await wait('!'+q(marker)+' && !'+q(more)+' && !'+q(panel),'virtual row unmounted without closing panel')
    })
    await scenario('narrow',async()=>{
      await load({width:48})
      await openMenu()
      await has(panel,'Route-7')
      await esc()
    })
    await scenario('mobile',async()=>{
      await load({mobile:true})
      const touch=await evaluate(`(async()=>{
        const el=${q(marker)}
        el.scrollIntoView({block:'center',inline:'center',behavior:'instant'})
        await new Promise(done=>requestAnimationFrame(()=>requestAnimationFrame(done)))
        const r=el.getBoundingClientRect()
        const x=r.left+r.width/2,y=r.top+r.height/2
        if(!el.contains(document.elementFromPoint(x,y))) throw Error('touch target obscured')
        return {x,y}
      })()`)
      await send('Input.dispatchTouchEvent',{type:'touchStart',touchPoints:[touch]})
      await send('Input.dispatchTouchEvent',{type:'touchEnd',touchPoints:[]})
      await has(panel,'Route-7')
      assert(await evaluate('(()=>{const r='+q(panel)+'.getBoundingClientRect();return r.left>=15&&r.right<=innerWidth-15&&r.height<=innerHeight*.7+1})()'))
      await shot('mobile')
      await esc()
    })
    await scenario('whitelist',async()=>{
      await load({shape:'whitelist'})
      await has(marker,'白名单暂停')
      await click(marker)
      await has(panel,'本次只检查了白名单暂停')
      f.shape='restored'
      await refresh()
      await has(panel,'本次没有记录到回避')
      await esc()
      assert.equal(await evaluate('document.activeElement.dataset.accountMore'),'21')
      assert(await evaluate(q(more)+'.closest("tr").querySelector("[data-testid=account-status-dot]")!==null'))
      await click('[data-testid="account-tools-trigger"]')
      await byText('button','状态')
      await click('[data-testid="account-tools-trigger"]')
      await openMenu()
      await has(panel,'本次只检查了白名单暂停')
      await esc()
    })
    await scenario('edit-test',async()=>{
      await load()
      const openEditor=async()=>{await click(selector);await wait('!!'+q('#edit-account-form'),'editor missing')}
      const save=async()=>{
        const n=f.edits
        await click('button[form="edit-account-form"][type="submit"]')
        await until(()=>f.edits===n+1,'account not saved')
        await wait('!'+q('#edit-account-form')+'?.getClientRects().length','editor stayed open')
      }
      const prior=f.reads.at(-1)
      await openEditor()
      await setInput('[data-tour="edit-account-form-name"]','Edited name')
      await save()
      await has(marker,'回避 1')
      await has('[data-avoidance="22"]','回避 1')
      assert(await evaluate(q(marker)+'.closest("tr").innerText.includes("Edited name")'))
      await openEditor()
      await byText('#edit-account-form .select-trigger','Route-7',false)
      await byText('#edit-account-form .select-option','Route-8',false)
      await save()
      assert.equal(f.row.proxy_id,8)
      await has(marker,'待刷新')
      await has('[data-avoidance="22"]','回避 1')
      assert.equal(f.reads.at(-1),prior)
      await refresh()
      await has(marker,'回避 1')
      await openMenu()
      await has(panel,'Route-8')
      await has(panel,'观察 1')
      await esc()

      const previousReads=f.reads.length
      await click('[data-testid="account-test"]')
      await wait('!!document.querySelector("[data-testid=account-test-single-mode]")||[...document.querySelectorAll("button")].some(b=>b.innerText.trim()==="开始测试")','test modal')
      await evaluate('document.querySelector("[data-testid=account-test-single-mode]")?.click()')
      await byText('button','开始测试')
      await has('body','测试完成！')
      assert.equal(f.tests,1)
      assert(!f.testInput.mapping_target && !f.testInput.preview_model)
      assert(!await evaluate('document.body.innerText.includes("测试失败")'))
      await byText('button','关闭')
      await wait('!document.body.innerText.includes("测试完成！")','test modal still open')
      assert.equal(f.reads.length,previousReads)
      await has(marker,'回避 1')
      await click(marker)
      await has(panel,'手动测试成功')
      await has(panel,'观察 1')
      await esc()
      f.row.rate_limit_reset_at=iso(Date.now()+300000)
      await refresh()
      assert.notEqual(f.reads.at(-1).sample,prior.sample)
      await has(marker,'回避 1')
      await has('body','限流中')
      await click(more)
      await byText('.action-menu-content button','恢复状态')
      await until(()=>f.restores===1,'restore-state was not called')
      await wait('!'+q(marker)+'.closest("tr").innerText.includes("限流中")','limit still present')
      await has(marker,'回避 1')
      await click(marker)
      await has(panel,'观察 1')
      await esc()

    })
    async function historyClick(trigger,kind) {
      const prev=f.history.length
      const start=Date.now(), group=kind==='stats'
      const stats=f.stats
      await click(trigger)
      await until(()=>f.history.length>prev,'no error records request for '+kind)
      const {p,ids}=f.history[prev]
      for(const [k,v] of Object.entries({scope:'all',error_owner:'provider',account_id:'21',view:'errors',finance:'include',display:'raw'})) assert.equal(p[k],v)
      assert(!p.status_codes && !p.platform && !p.model)
      if(group) {
        assert.equal(p.group_id,'11')
        assert.equal(Date.parse(p.start_time),Date.parse(stats.window_start))
        assert.equal(Date.parse(p.end_time),Date.parse(stats.window_end))
        assert.deepEqual(ids,[701,702])
        await wait('[701,702].every(id=>document.querySelector(\'#ops-error-records tr [title="case-\'+id+\'"]\'))','matching request IDs did not render')
        assert.equal(await evaluate('document.querySelectorAll(\'#ops-error-records tr [title^="case-"]\').length'),2)
        await shot('history')
      } else {
        assert(!p.group_id)
        const end=Date.parse(p.end_time)
        assert(end>=start && end<=Date.now())
        assert.equal(Date.parse(p.start_time),kind==='recent'?Date.parse(f.lastFailure)-3600000:end-86400000)
      }
    }
    f.reset()
    await scenario('stats',async()=>{
      await load({group:true})
      await click('[data-testid="account-tools-trigger"]')
      await byText('button','时段统计')
      await click('[data-testid="account-tools-trigger"]')
      await has('button[data-testid="today-upstream-errors"]','2')
      await historyClick('button[data-testid="today-upstream-errors"]','stats')
    })
    for (const shape of ['sparse','whitelist']) await scenario('history-'+shape,async()=>{
      await load({shape,group:true})
      await click(marker)
      await historyClick('[data-testid="avoidance-history"]',shape==='sparse'?'recent':'day')
    })
    await scenario('disabled',async()=>{
      await load({ops:false})
      await click('[data-testid="account-tools-trigger"]')
      await byText('button','时段统计')
      await click('[data-testid="account-tools-trigger"]')
      await sleep(300)
      assert(!await evaluate('!!document.querySelector("[data-testid=today-upstream-errors]")'))
      await click(marker)
      await click('[data-testid="avoidance-history"]')
      await wait('location.pathname==="/admin/settings"','monitoring disabled did not redirect')
      await wait('!!'+q('#settings-tab-gateway'),'settings page missing after redirect')
      assert(!e.requests.some(([m,path])=>path.startsWith('/api/v1/admin/settings')&&m!=='GET'))
    })
    await scenario('failure-rules',async()=>{
      f.rules = {
        openai_403:{mode:'escalate',revision:8,threshold:3,window_minutes:180,pause_minutes:10},
        model:{second_seconds:10,later_seconds:45,observe_minutes:30},
        proxy:{enabled:true,threshold:4,window_seconds:60,pause_seconds:600,collapse_seconds:3},
        transport:{enabled:true,reachability_seconds:30,proxy_auth_seconds:600},
        health:{enabled:false,is_default:true,failure_threshold:10,window_minutes:2,cooldown_minutes:5}
      }
      const route = '/api/v1/admin/settings'
      const reads = () => e.requests.filter(([m,p])=>p===route && m==='GET').length
      const start = reads()
      const lang = await send('Page.addScriptToEvaluateOnNewDocument',{source:'localStorage.setItem("sub2api_locale","zh")'})
      try {
        await navigate('/admin/settings','#settings-tab-gateway')
      } finally {
        await send('Page.removeScriptToEvaluateOnNewDocument',{identifier:lang.identifier})
      }
      await click('#settings-tab-gateway')
      const box = '[data-testid="failure-rules"]'
      // A new document loads settings for both the sidebar and the page.
      await wait('!!'+q(box+' input[value="temp_only"]'),'policy did not load')
      const belowTabs = selector => '(()=>{const r='+q(selector)+'?.getBoundingClientRect();return !!r && r.width>0 && r.top>='+q('.settings-tabs-shell')+'.getBoundingClientRect().bottom && r.bottom<=innerHeight})()'
      const visibleRule = async id => {
        const target = '#rule-'+id
        await click('[data-rule-target="'+id+'"]')
        await wait('document.activeElement==='+q(target)+' && '+belowTabs(target),'rule hidden under tabs: '+id)
      }
      const loaded = reads()
      assert.equal(loaded,start+2)
      await click('[data-rule="proxy"] summary')
      await wait(q('[data-rule="proxy"]')+'.open && '+q('[data-rule="proxy"] p')+'.innerText.includes("4")','deployed threshold missing')
      await has('#failure-title','上游故障处置')
      await evaluate('document.fonts.ready.then(()=>true)')
      assert(!await evaluate('document.body.innerText.includes("Cannot read properties")'),'invalid settings fixture')
      await shot('failure-rules')
      await visibleRule('balance')
      assert.equal(await evaluate('location.pathname'),'/admin/settings')
      await visibleRule('refusal')
      await click(box+' input[value="temp_only"]')
      await click('[data-testid="save-refusal"]')
      await wait(q('[data-testid="save-refusal"]')+'.disabled && /Saved|已保存/.test('+q(box+' [role=status]')+'?.innerText)','save result missing')
      assert.deepEqual(f.policyRequest, {mode:'temp_only',base_revision:8})
      assert.equal(reads(),loaded)
      await send('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:true})
      await wait('innerWidth===390','mobile viewport did not settle')
      // Let AppLayout finish its responsive margin transition before positioning.
      await sleep(350)
      await visibleRule('refusal')
      await wait([belowTabs('#rule-refusal'), belowTabs(box+' input[value="temp_only"]'),
        belowTabs('[data-testid="save-refusal"]'), q(box+' input[value="temp_only"]')+'.checked'].join(' && '),
        'mobile policy controls outside viewport')
      await has('#rule-refusal','上游反复拒绝请求')
      assert(!await evaluate('document.body.innerText.includes("Cannot read properties")'),'invalid mobile fixture')
      assert.equal(reads(),loaded)
      assert(await evaluate(q(box)+'.scrollWidth <= '+q(box)+'.clientWidth + 1'),'mobile rule card overflow')
      assert.deepEqual(e.requests.filter(([m,path])=>path.startsWith(route)&&m!=='GET'),[['PUT',route+'/openai-403-policy']])
      await shot('failure-rules-mobile')
    })
  }
  assert.equal(e.failures.length,0,'Failed scenarios: '+e.failures.map(f=>f.name).join(', '))
  e.passed=true
}
