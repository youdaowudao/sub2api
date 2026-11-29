// Remote CI only. Exercise the actual built admin routes against an isolated
// fixture API, never a deployed service. The CSS viewport is adjusted at
// both 100% and 125% desktop zoom (CSS width = physical width / zoom).
import { spawn } from 'node:child_process'
import { createServer } from 'node:http'
import { mkdtemp, readFile, stat, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { dirname, extname, join, resolve, sep } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const dist = join(root, 'backend/internal/web/dist')
const user = { id: 1, email: 'admin@example.invalid', username: 'Fixture administrator', role: 'admin', balance: 100, concurrency: 2, status: 'active', run_mode: 'standard' }
const settings = { site_name: 'Video validation', registration_enabled: false, backend_mode_enabled: false, custom_menu_items: [], guide_enabled: false }
const time = '2026-11-29T00:00:00Z'
const rule = (price, unit = 'per_item') => ({ resolution: '1440p', min_seconds: 5, max_seconds: 15, unit, price, has_reference_video: false })
const priceCard = { platform: 'openai', models: ['video-public'], billing_mode: 'video', per_request_price: null, intervals: [], video_rules: [rule(0.7)], input_price: null, output_price: null, cache_read_price: null, cache_write_price: null, image_input_price: null, image_output_price: null, time_pricing: null }
let group = { id: 11, name: 'Video group', description: 'Fixture', platform: 'openai', status: 'active', subscription_type: 'standard', rate_multiplier: 1, video_rate_independent: false, video_rate_multiplier: 1, sort_order: 1, is_exclusive: false, account_count: 1, model_pricing: [priceCard], long_context_pricing_enabled: false, supported_model_scopes: [], model_allowlist: { enabled: false, models: [] }, created_at: time, updated_at: time }
function quote() { return { id: group.id, name:group.name, platform:group.platform, rate_multiplier:group.rate_multiplier, video_rate_independent:group.video_rate_independent, video_rate_multiplier:group.video_rate_multiplier, model_pricing:group.model_pricing, channel:null } }
let account = { id: 21, name: 'Video provider account', platform: 'openai', type: 'apikey', status: 'active', schedulable: true, priority: 1, concurrency: 1, current_concurrency: 0, rate_multiplier: 1, credentials_status: { has_api_key: true }, group_ids: [11], extra: {}, proxy_id: null, created_at: time, updated_at: time,
  credentials: { base_url:'https://provider.example.invalid', openai_capabilities:['videos'], model_mapping:{'video-public':'provider-video'}, openai_videos:{resolutions:['1440p'],min_seconds:5,max_seconds:10,default_seconds:5,allowed_seconds:[5,10],cost_rules:[rule(0.60)],model_overrides:{'provider-video':{cost_rules:[rule(0.60)],expected_minutes:2,longest_observed_minutes:5,timing_note:'Fixture sample'}}} } }
function accountDetail() {return {...account, groups:[group], video_pricing_comparison:[quote()]}}
const warning = {account_id:21,account_name:account.name,group_id:11,group_name:group.name,model:'video-public',resolution:'1440p',min_seconds:5,max_seconds:5,selling_amount:0.7,cost_amount:0.6,selling_unit:'per_item',cost_unit:'per_item',reason:'below_threshold'}
const task = {task_id:'video_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',user_id:2,user_email:'buyer@example.invalid',user_name:'Buyer',group_id:11,group_name:group.name,account_id:21,account_name:account.name,account_deleted:false,model:'video-public',upstream_model:'provider-video',seconds:5,resolution:'1440p',hold_amount:0.7,status:'completed',billing_state:'charged',upstream_task_id:'fixture-task',failure_reason:'',risk:false,created_at:time,settled_at:time}
const tasks = [{...task,upstream_cost:0.8,profit:-0.1},{...task,task_id:'video_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb',upstream_cost:0,profit:0.7},{...task,task_id:'video_cccccccccccccccccccccccccccccccc',status:'failed',billing_state:'refunded',upstream_cost:0.6,failure_reason:'upstream_failed'}]
tasks.push({...task,task_id:'video_dddddddddddddddddddddddddddddddd'})
const chargePositiveID='video_eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee'
const chargeZeroID='video_ffffffffffffffffffffffffffffffff'
tasks.push({...task,task_id:chargePositiveID,status:'failed',billing_state:'refunded',failure_reason:'tracking_expired',risk:true,upstream_cost:0.6})
tasks.push({...task,task_id:chargeZeroID,status:'failed',billing_state:'refunded',failure_reason:'upstream_rejected',risk:true})
const maximumQuota='9223372036854775807'
const positiveEvidence={checked_at:time,quota:maximumQuota,quota_per_unit:'1',amount:maximumQuota,ratio_checked_at:time,display_type:'USD'}
const zeroEvidence={checked_at:time,quota:'0'}
let taskListCalls=0,positiveChecks=0,zeroChecks=0

const taskExpected=tasks.map(row=>({id:row.task_id,cost:row.upstream_cost==null?'—':'$'+row.upstream_cost.toFixed(8),profit:row.profit==null?'—':'$'+row.profit.toFixed(8)}))
const page = items => ({ items, total:items.length, page:1, page_size:20, pages:1 })
const changes = []
const mime = {'.html':'text/html','.js':'text/javascript','.css':'text/css','.svg':'image/svg+xml','.png':'image/png','.woff2':'font/woff2','.json':'application/json'}
const server = createServer(async(req,res)=>{
  try {
    const requestURL = new URL(req.url,'http://127.0.0.1')
    const path = requestURL.pathname
    if(path.startsWith('/api/v1/')){
      let data = {}
      if(req.method==='PUT' && path==='/api/v1/admin/accounts/21'){
        let raw='';for await(const chunk of req)raw+=chunk
        const input=JSON.parse(raw);changes.push({kind:'account',input})
        account={...account,...input,credentials:{...account.credentials,...input.credentials}}
        data={...accountDetail(),video_price_warnings:[warning]}
      }else if(req.method==='PUT' && path==='/api/v1/admin/groups/11'){
        let raw='';for await(const chunk of req)raw+=chunk
        const input=JSON.parse(raw);changes.push({kind:'group',input})
        group={...group,...input};data={...group,video_price_warnings:[warning]}
      }else if(path==='/api/v1/settings/public')data=settings
      else if(path==='/api/v1/auth/me')data=user
      else if(path==='/api/v1/admin/accounts')data=page([accountDetail()])
      else if(path==='/api/v1/admin/accounts/21')data=accountDetail()
      else if(path==='/api/v1/admin/groups/all')data=[{...group,video_pricing_comparison:quote()}]
      else if(path==='/api/v1/admin/groups')data=page([group])
      else if(path==='/api/v1/admin/groups/11')data=group
      else if(path==='/api/v1/admin/video-tasks'){
        taskListCalls++
        data=page(tasks.filter(row=>requestURL.searchParams.get('risk_only')!=='true'||row.risk))
      }else if(req.method==='POST'&&path.startsWith('/api/v1/admin/video-tasks/')&&path.endsWith('/check-upstream-charge')){
        const id=path.split('/')[5]
        const row=tasks.find(row=>row.task_id===id)
        if(id===chargePositiveID){
          positiveChecks++
          await sleep(400)
          if(positiveChecks===2)data={outcome:'no_record',reason:'no_record',risk:true}
          else if(positiveChecks===3){delete row.upstream_charge_check;data={outcome:'invalidated',reason:'conflict',risk:true}}
          else{row.upstream_charge_check=positiveEvidence;data={outcome:'confirmed',risk:true,upstream_charge_check:positiveEvidence}}
        }else if(id===chargeZeroID){
          zeroChecks++
          row.upstream_charge_check=zeroEvidence;row.risk=false
          data={outcome:'confirmed',risk:false,upstream_charge_check:zeroEvidence}
        }else throw new Error('unexpected charge request '+id)
      }
      else if(path.includes('/proxies'))data=[]
      else if(path.endsWith('/today-stats'))data={requests:0,input_tokens:0,output_tokens:0,actual_cost:0,total_cost:0,standard_cost:0}
      else if(path.endsWith('/live-capability'))data={supported:false}
      else if(path.endsWith('/settings'))data=settings
      else if(path.includes('/plugins')||path.includes('/announcements'))data=[]
      res.setHeader('content-type','application/json')
      res.end(JSON.stringify({code:0,message:'ok',data}));return
    }
    let file=resolve(dist,'.'+path)
    if(!file.startsWith(dist+sep)&&file!==dist)throw new Error('invalid path')
    try {if(!(await stat(file)).isFile())file=join(dist,'index.html')}catch{file=join(dist,'index.html')}
    let body=await readFile(file)
    if(file.endsWith('index.html')) body=Buffer.from(body.toString().replace('</head>', '<script>window.__APP_CONFIG__='+JSON.stringify(settings)+'</script></head>'))
    res.setHeader('content-type',mime[extname(file)]??'application/octet-stream')
    res.end(body)
  }catch(error){res.statusCode=500;res.end(String(error))}
})
await new Promise((resolve,reject)=>{server.once('error',reject);server.listen(0,'127.0.0.1',resolve)})
const base='http://127.0.0.1:'+server.address().port
const profile=await mkdtemp(join(tmpdir(),'video-relay-ci-'))
const chromePath=process.env.CHROME_BIN || process.env.CHROME_PATH || 'google-chrome'
const chrome=spawn(chromePath,['--headless=new','--no-sandbox','--disable-gpu','--no-first-run','--disable-dev-shm-usage','--no-default-browser-check','--remote-debugging-port=0','--user-data-dir='+profile,'--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.0.0.1','about:blank'],{stdio:'ignore'})
const sleep=ms=>new Promise(r=>setTimeout(r,ms))
const assert=(condition,message)=>{if(!condition)throw new Error(message)}
async function until(fn,message,timeout=15000){
  const stop=Date.now()+timeout
  while(Date.now()<stop){const value=await fn();if(value)return value;await sleep(100)}
  throw new Error(message)
}
let ws
try {
  const port=await until(async()=>{try{return (await readFile(join(profile,'DevToolsActivePort'),'utf8')).split('\n')[0]}catch{return null}},'Chrome debugger not ready')
  const wsURL=await until(async()=>{try{const pages=await(await fetch('http://127.0.0.1:'+port+'/json/list')).json();return pages.find(p=>p.type==='page')?.webSocketDebuggerUrl}catch{return null}},'Chrome page not ready')
  ws=new WebSocket(wsURL)
  await new Promise((resolve,reject)=>{ws.addEventListener('open',resolve,{once:true});ws.addEventListener('error',reject,{once:true})})
  const pending=new Map();let seq=0
  ws.addEventListener('message',event=>{const msg=JSON.parse(event.data);if(pending.has(msg.id)){pending.get(msg.id)(msg);pending.delete(msg.id)}})
  function send(method,params={}){
    return new Promise((resolve,reject)=>{const id=++seq;pending.set(id,msg=>msg.error?reject(new Error(method+': '+msg.error.message)):resolve(msg.result));ws.send(JSON.stringify({id,method,params}))})
  }
  async function evaluate(expression){
    const result=await send('Runtime.evaluate',{expression,awaitPromise:true,returnByValue:true})
    if(result.exceptionDetails)throw new Error(result.exceptionDetails.text+': '+result.exceptionDetails.exception?.description)
    return result.result.value
  }
  await send('Page.enable');await send('Runtime.enable')
  const bootstrapScript=await send('Page.addScriptToEvaluateOnNewDocument',{source:'if(location.origin==='+JSON.stringify(base)+'){localStorage.setItem("auth_token","fixture-session"); localStorage.setItem("auth_user",'+JSON.stringify(JSON.stringify(user))+');localStorage.setItem("sub2api_locale","en");localStorage.setItem("theme","light");}'})
  async function navigate(path,selector){
    await send('Page.navigate',{url:base+path})
    await until(()=>evaluate('!!document.querySelector('+JSON.stringify(selector)+')'),'page did not render '+path+' '+selector,30000)
  }
  async function click(selector){
    await until(()=>evaluate('!!document.querySelector('+JSON.stringify(selector)+')'),'missing '+selector)
    await evaluate('document.querySelector('+JSON.stringify(selector)+').click()')
  }
  async function setInput(selector,value){
    await evaluate('(()=>{const e=document.querySelector('+JSON.stringify(selector)+');if(!e)throw new Error("missing input");e.value='+JSON.stringify(value)+';e.dispatchEvent(new Event("input",{bubbles:true}));e.dispatchEvent(new Event("change",{bubbles:true}));})()')
  }
  const widths=[1920,1680,1600,1536,1440,1366,1280,1180,1024,900,820,768,600,430,414,390,375,360,320]
  let matrices=0
  const layoutFailures=[]
  async function matrix(label,selector,taskLayout=false){
    for(const zoom of [1,1.25])for(const physical of widths){
      const width=Math.floor(physical/zoom)
      await send('Emulation.setDeviceMetricsOverride',{width,height:Math.floor(1100/zoom),deviceScaleFactor:zoom,mobile:false})
      const expectedDesktop=width>=768
      if(taskLayout){
        await until(()=>evaluate(`(()=>{const root=document.querySelector(${JSON.stringify(selector)});if(!root)return false;const desktop=!!root.querySelector('table');const mobile=!!root.querySelector('[data-row-id] [data-field="profit"]');return innerWidth===${width}&&desktop===${expectedDesktop}&&mobile!==${expectedDesktop}&&root.querySelectorAll('[data-testid="video-task-profit"]').length===${tasks.length}})()`),'video tasks did not switch to '+(expectedDesktop?'desktop':'mobile')+' at '+physical+'/'+zoom)
      }
      // AppLayout has a 300ms responsive transition. Measure the settled
      // page, not a transient width during the resize animation.
      await sleep(350)
      const result=await evaluate(`(()=>{
        const root=document.querySelector(${JSON.stringify(selector)})
        if(!root)return {missing:true}
        const r=root.getBoundingClientRect()
        const visible=e=>{const s=getComputedStyle(e);return s.display!=="none"&&s.visibility!=="hidden"&&e.getClientRects().length}
        const outside=[]
        const amounts=[]
        if(!${taskLayout}){
          for(const e of root.querySelectorAll("input,select,textarea,button,label")){
            if(!visible(e))continue
            const v=e.getBoundingClientRect()
            if(v.width>0&&(v.left<r.left-2||v.right>r.right+2))outside.push(e.tagName+":"+e.getAttribute("placeholder"))
          }
        }else{
          for(const expected of ${JSON.stringify(taskExpected)}){
            const row=root.querySelector('[data-row-id="'+expected.id+'"]')
            const cost=row?.querySelector('[data-testid="video-task-cost"]')
            const profit=row?.querySelector('[data-testid="video-task-profit"]')
            if(!row||!cost||!profit||cost.textContent.trim()!==expected.cost||profit.textContent.trim()!==expected.profit)amounts.push(expected.id)
            const charge=row?.querySelector('[data-testid="upstream-charge-quota"]')
            const amount=row?.querySelector('[data-testid="upstream-charge-amount"]')
            const checkButton=row?.querySelector('[data-testid="check-upstream-charge"]')
            if(expected.id===${JSON.stringify(chargePositiveID)}&&(!charge?.textContent.includes(${JSON.stringify(maximumQuota)})||!amount?.textContent.includes(${JSON.stringify(maximumQuota)})||!checkButton))amounts.push(expected.id+": exact verified consumption")
            if(expected.id===${JSON.stringify(chargeZeroID)}&&(!charge?.textContent.includes("No upstream charge in the verified record")||!checkButton||amount))amounts.push(expected.id+": zero evidence")
            if(row&&!${expectedDesktop}){
              const card=row.getBoundingClientRect()
              if(card.left<r.left-2||card.right>r.right+2||row.scrollWidth>row.clientWidth+2)outside.push(expected.id+": card")
              for(const cell of [cost,profit,charge,amount,checkButton]){
                if(!cell)continue
                const rect=cell.getBoundingClientRect()
                if(rect.left<card.left-2||rect.right>card.right+2)outside.push(expected.id+": amount")
              }
            }
          }
        }
        const docWidth=document.documentElement.scrollWidth
        const docOverflow=docWidth>innerWidth+2
        const overflowCandidates=docOverflow?[...document.querySelectorAll("body *")].filter(visible).flatMap(e=>{
          const v=e.getBoundingClientRect()
          // A closed mobile sidebar is translated to the left; it cannot
          // account for excess document width on the right.
          if(v.right<=innerWidth+2)return []
          // A wide table inside a scrolling container is intentional;
          // identify only elements extending beyond the page without clipping.
          for(let a=e.parentElement;a&&a!==document.body;a=a.parentElement){
            const x=getComputedStyle(a).overflowX
            if(["auto","scroll","hidden","clip"].includes(x)){
              const rect=a.getBoundingClientRect()
              if(rect.left>=-2&&rect.right<=innerWidth+2)return []
            }
          }
          return [{tag:e.tagName,id:e.id||undefined,classes:typeof e.className==="string"?e.className.slice(0,100):undefined,left:Math.round(v.left),right:Math.round(v.right)}]
        }).slice(0,12):[]
        return {width:innerWidth,docWidth,rootWidth:r.width,outside,amounts,docOverflow,overflowCandidates}
      })()`)
      assert(!result.missing&&result.rootWidth>0,label+' missing at '+physical+'/'+zoom)
      if(result.docOverflow||result.outside.length||result.amounts.length){
        const failure=label+' layout '+physical+'/'+zoom+' '+JSON.stringify(result)
        layoutFailures.push(failure)
        console.error('FAIL '+failure)
        continue
      }
      console.log('PASS layout',label,physical,zoom===1?'100%':'125%',result.width,taskLayout?(expectedDesktop?'desktop table':'mobile cards'):'')
      matrices++
    }
    await send('Emulation.setDeviceMetricsOverride',{width:1440,height:1100,deviceScaleFactor:1,mobile:false})
  }
  await send('Emulation.setDeviceMetricsOverride',{width:1440,height:1100,deviceScaleFactor:1,mobile:false})
  await navigate('/admin/accounts','[data-testid="account-edit"]')
  await click('[data-testid="account-edit"]')
  await until(()=>evaluate('!!document.querySelector(\'[data-testid="video-settings-specification"]\')'),'video account editor did not render')
  await matrix('account specification','[data-testid="video-settings-specification"]')
  assert(await evaluate('document.querySelector(\'[data-testid="openai-video-default-seconds"]\').value')==='5','account original value')
  await setInput('[data-testid="openai-video-default-seconds"]','10')
  await click('button[form="edit-account-form"][type="submit"]')
  await until(()=>changes.some(x=>x.kind==='account'),'account save did not reach fixture')
  assert(changes.find(x=>x.kind==='account').input.credentials.openai_videos.default_seconds===10,'account saved duration')
  assert(changes.find(x=>x.kind==='account').input.credentials.openai_videos.model_overrides['provider-video'].cost_rules[0].price===0.6,'account cost override preserved')
  await until(()=>evaluate('!!document.querySelector(\'[data-testid="video-price-warnings"]\')'),'account parent warning missing')
  await click('[data-testid="account-edit"]')
  await until(()=>evaluate('document.querySelector(\'[data-testid="openai-video-default-seconds"]\')?.value==="10"'),'account reopen not updated')
  await navigate('/admin/groups','[data-testid="group-edit"]')
  await click('[data-testid="group-edit"]')
  await until(()=>evaluate('!!document.querySelector(\'[data-testid="pricing-entry-toggle"]\')'),'group pricing editor missing')
  await click('[data-testid="pricing-entry-toggle"]')
  await until(()=>evaluate('!!document.querySelector(\'[data-testid="video-price-rules"]\')'),'group rules missing')
  await matrix('group rules','[data-testid="video-price-rules"]')
  await setInput('[data-testid="video-price-rules"] input[step="any"]','0.9')
  await click('button[form="edit-group-form"][type="submit"]')
  await until(()=>changes.some(x=>x.kind==='group'),'group save did not reach fixture')
  const savedGroup=changes.find(x=>x.kind==='group').input.model_pricing[0]
  assert(savedGroup.video_rules[0].price===0.9&&savedGroup.per_request_price===null&&savedGroup.intervals.length===0,'group rule save preserved exclusive mode')
  await until(()=>evaluate('!!document.querySelector(\'[data-testid="video-price-warnings"]\')'),'group parent warning missing')
  await click('[data-testid="group-edit"]')
  await until(()=>evaluate('!!document.querySelector(\'[data-testid="pricing-entry-toggle"]\')'),'group reopen missing')
  await click('[data-testid="pricing-entry-toggle"]')
  assert(await evaluate('document.querySelector(\'[data-testid="video-price-rules"] input[step="any"]\')?.value')==='0.9','group reopen price')
  await navigate('/admin/video-tasks','[data-testid="video-task-data"] [data-row-id]')
  await until(()=>evaluate('document.body.textContent.includes("$-0.10000000")&&document.body.textContent.includes("$0.00000000")'),'task cost / profit missing')
  assert(positiveChecks===0&&zeroChecks===0,'page load must not check upstream')
  const positiveRow='[data-row-id="'+chargePositiveID+'"]'
  const zeroRow='[data-row-id="'+chargeZeroID+'"]'
  const checkButton=' [data-testid="check-upstream-charge"]'
  const quotaSelector=' [data-testid="upstream-charge-quota"]'
  const amountSelector=' [data-testid="upstream-charge-amount"]'
  const messageSelector=' [data-testid="upstream-charge-message"]'
  const rowText=(selector,text)=>evaluate('document.querySelector('+JSON.stringify(selector)+')?.textContent.includes('+JSON.stringify(text)+')')
  await send('Emulation.setDeviceMetricsOverride',{width:1180,height:1100,deviceScaleFactor:1,mobile:false})
  await until(()=>evaluate('!!document.querySelector('+JSON.stringify(positiveRow+checkButton)+')'),'charge button missing')
  await click(positiveRow+checkButton)
  await until(()=>evaluate('document.querySelector('+JSON.stringify(positiveRow+checkButton)+')?.disabled===true'),'charge button not disabled while checking')
  await until(()=>rowText(positiveRow+amountSelector,maximumQuota),'exact positive charge missing')
  assert(await rowText(positiveRow+quotaSelector,maximumQuota),'exact quota missing')
  assert(await rowText(positiveRow,'Whether upstream refunds are visible through this interface is unverified.'),'consumption gross-amount note missing')
  assert(!(await rowText(positiveRow,'$'+maximumQuota)),'consumption incorrectly displayed as cash')
  await click(positiveRow+checkButton)
  await until(()=>rowText(positiveRow+messageSelector,'previous dated verification is preserved'),'unconfirmed check did not preserve evidence')
  assert(await rowText(positiveRow+amountSelector,maximumQuota),'previous amount lost')
  await click(positiveRow+checkButton)
  await until(()=>rowText(positiveRow+messageSelector,'previous verification is no longer valid'),'conflict did not invalidate evidence')
  assert(!(await evaluate('!!document.querySelector('+JSON.stringify(positiveRow+quotaSelector)+')')),'stale evidence still rendered')
  await click(positiveRow+checkButton)
  await until(()=>rowText(positiveRow+amountSelector,maximumQuota),'recheck did not restore confirmed evidence')
  assert(positiveChecks===4&&zeroChecks===0,'unexpected automatic charge requests')
  await click('form input[type="checkbox"]')
  const originalCompletedRow='[data-row-id="video_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"]'
  await until(()=>evaluate('!!document.querySelector('+JSON.stringify(zeroRow+checkButton)+')&&!document.querySelector('+JSON.stringify(originalCompletedRow)+')'),'risk filter did not load')
  const listsBeforeZero=taskListCalls
  await click(zeroRow+checkButton)
  await until(()=>evaluate('!document.querySelector('+JSON.stringify(zeroRow)+')&&document.body.textContent.includes("Removed from this risk filter.")'),'zero check did not remove row')
  assert(taskListCalls===listsBeforeZero+1,'zero confirmation must perform exactly one list refresh')
  assert(positiveChecks===4&&zeroChecks===1,'filter must not trigger checks')
  await click('form input[type="checkbox"]')
  await until(()=>rowText(zeroRow+quotaSelector,'No upstream charge in the verified record'),'zero evidence did not survive refresh')
  console.log('PASS upstream charge check: explicit action, per-row progress, exact maximum quota and amount, unconfirmed preservation, conflict invalidation, recheck, zero/risk refresh')
  await matrix('video tasks','[data-testid="video-task-data"]',true)
  assert(matrices===114&&layoutFailures.length===0,'layout matrix '+matrices+'/114, failures '+layoutFailures.length+' (see FAIL layout results above)')
  console.log('PASS real admin routes: account read/edit/save/reopen, group rule read/edit/save/reopen, persistent warnings, video task cost/profit; matrix '+matrices+'/114')
  // Keep the original English matrix unchanged; additionally verify the
  // real Chinese locale and exact strings on the actual task page.
  await send('Page.removeScriptToEvaluateOnNewDocument',{identifier:bootstrapScript.identifier})
  await evaluate('localStorage.setItem("sub2api_locale","zh")')
  await send('Page.reload')
  await until(()=>rowText(positiveRow+quotaSelector,'上游消费记录 '+maximumQuota+' 额度'),'Chinese quota missing')
  assert(await rowText(positiveRow+amountSelector,'上游计价单位（按核查时比例折算）：'+maximumQuota),'Chinese exact amount missing')
  assert(await rowText(positiveRow,'核查时未见同号退还记录；上游退还记录能否经此接口看到尚未核实'),'Chinese gross consumption note missing')
  assert(await rowText(positiveRow+checkButton,'核查上游扣费'),'Chinese button missing')
  assert(await rowText(zeroRow+quotaSelector,'上游未扣费（核查记录为 0）'),'Chinese zero confirmation missing')
  await sleep(350)
  assert(await evaluate('document.documentElement.scrollWidth<=innerWidth+2'),'Chinese task page overflow')
  assert(positiveChecks===4&&zeroChecks===1,'language reload must not trigger checks')
  console.log('PASS upstream charge check Chinese locale: exact quota, amount, zero, button, gross note and page overflow check')

} finally {
  ws?.close()
  chrome.kill('SIGTERM')
  server.close()
  await sleep(200)
  await rm(profile,{recursive:true,force:true})
}
