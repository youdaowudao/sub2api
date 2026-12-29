// Remote CI only. Exercise the actual built admin and user routes against an isolated
// fixture API, never a deployed service. The CSS viewport is adjusted at
// both 100% and 125% desktop zoom (CSS width = physical width / zoom).
import { accountFixture, checkAccountAvoidance } from './account-avoidance-browser.mjs'
import { spawn } from 'node:child_process'
import { createServer } from 'node:http'
import { mkdir, mkdtemp, readFile, stat, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { dirname, extname, join, resolve, sep } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const args = process.argv.slice(2)
if (args.length && (args.length !== 1 || !['--avoidance=baseline','--avoidance=candidate'].includes(args[0]))) throw new Error('invalid browser matrix')
const mode = args[0]?.split('=')[1]
const dist = join(root, mode === 'baseline' ? '.baseline-accounts' : '', 'backend/internal/web/dist')
const user = { id: 1, email: 'admin@example.invalid', username: 'Fixture administrator', role: 'admin', balance: 100, concurrency: 2, status: 'active', run_mode: 'standard' }
let fixtureUser = user
let fixtureSession = 'fixture.'+Buffer.from(JSON.stringify({user_id:user.id,sid:'video-browser-fixture'})).toString('base64url')+'.synthetic'
const settings = { codex_scripts: 'https://cdn.example/quick-start/', site_name: 'Video validation', registration_enabled: false, backend_mode_enabled: false, custom_menu_items: [], guide_enabled: false }
const operatorCatalog = [...(await readFile(join(root,'backend/internal/pkg/adminaccess/catalog.go'),'utf8')).matchAll(/Permission\{"([^"]+)", "([^"]+)", "([^"]+)", "([^"]+)"\}/g)].map(([,id,label,category,scope])=>({id,label,category,scope}))
let operatorKeys=[]
const operatorKeyWrites=[]

const time = '2026-11-29T00:00:00Z'
const rule = (price, unit = 'per_item') => ({ resolution: '1440p', min_seconds: 5, max_seconds: 15, unit, price, has_reference_video: false })
const priceCard = { platform: 'openai', models: ['video-public','video-public-alt'], billing_mode: 'video', per_request_price: null, intervals: [], video_rules: [rule(0.7)], input_price: null, output_price: null, cache_read_price: null, cache_write_price: null, image_input_price: null, image_output_price: null, time_pricing: null }
let group = { id: 11, name: 'Video group', description: 'Fixture', platform: 'openai', status: 'active', subscription_type: 'standard', rate_multiplier: 1, video_rate_independent: false, video_rate_multiplier: 1, sort_order: 1, is_exclusive: false, account_count: 1, model_pricing: [priceCard,{...priceCard,models:['public-image','public-speech'],billing_mode:'per_request',video_rules:[],per_request_price:0.3}], long_context_pricing_enabled: false, supported_model_scopes: [], model_allowlist: { enabled: false, models: [] }, created_at: time, updated_at: time }
function quote() { return { id: group.id, name:group.name, platform:group.platform, rate_multiplier:group.rate_multiplier, video_rate_independent:group.video_rate_independent, video_rate_multiplier:group.video_rate_multiplier, model_pricing:group.model_pricing, channel:null } }
let account = { id: 21, name: 'Video provider account', platform: 'openai', type: 'apikey', status: 'active', schedulable: true, priority: 1, concurrency: 1, current_concurrency: 0, rate_multiplier: 1, credentials_status: { has_api_key: true }, group_ids: [11], extra: {}, proxy_id: null, created_at: time, updated_at: time,
  credentials: { base_url:'https://provider.example.invalid', openai_capabilities:['videos','chat_completions','images'], model_mapping:{'video-public':'provider-video','video-public-alt':'provider-video-alt','public-image':'provider-image','public-chat':'provider-chat','public-speech':'provider-speech'}, openai_videos:{resolutions:['1440p'],min_seconds:5,max_seconds:10,default_seconds:5,allowed_seconds:[5,10],cost_rules:[rule(0.60)],model_overrides:{'provider-video':{cost_rules:[rule(0.60)],models_by_seconds:{'10':'provider-video-10'},expected_minutes:2,longest_observed_minutes:5,timing_note:'Fixture sample'}}} } }
function accountDetail(includeQuote=false) {return {...account, groups:[group], ...(includeQuote?{video_pricing_comparison:[quote()]}:{})}}
const warning = {account_id:21,account_name:account.name,group_id:11,group_name:group.name,model:'video-public',resolution:'1440p',min_seconds:5,max_seconds:5,selling_amount:0.7,cost_amount:0.6,selling_unit:'per_item',cost_unit:'per_item',has_reference_video:false,reason:'below_threshold'}
const task = {task_id:'video_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',user_id:2,user_email:'buyer@example.invalid',user_name:'Buyer',group_id:11,group_name:group.name,account_id:21,account_name:account.name,account_deleted:false,model:'video-public',upstream_model:'provider-video',seconds:5,resolution:'1440p',hold_amount:0.7,status:'completed',billing_state:'charged',upstream_task_id:'fixture-task',failure_reason:'',risk:false,created_at:time,settled_at:time}
const retentionEnd=Date.parse(time)/1000+168*3600
const storageLegacy={storage_state:null,storage_due_at:null,storage_size:null,storage_attempts:0,storage_error:null,storage_versioned:false,storage_expired:false,retention_expires_at:null}
Object.assign(task,storageLegacy)
const statusRecordFirst='record-first-'.padEnd(128,'a'),statusRecordLatest='record-latest-'.padEnd(128,'b'),statusTaskRecord='task-record-'.padEnd(128,'c')
const tasks = [
  {...task,billing:{state:"charged",maximum_amount:"0.70000000",charged_amount:"0.69999999",refunded_amount:"0.00000001",basis:"fixed",reference_seconds:null},upstream_status_ids:{id:{first:statusRecordFirst,latest:statusRecordLatest},task_id:{first:statusTaskRecord,latest:statusTaskRecord}},upstream_cost:0.8,profit:-0.1,storage_state:'stored',storage_due_at:time,storage_size:1048576,storage_attempts:1,retention_expires_at:retentionEnd},
  {...task,task_id:'video_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb',upstream_cost:0,profit:0.7,storage_state:'failed',storage_due_at:time,storage_error:'cleanup_failed',storage_size:1048576,storage_attempts:5,retention_expires_at:retentionEnd},
  {...task,task_id:'video_cccccccccccccccccccccccccccccccc',status:'failed',billing_state:'refunded',upstream_cost:0.6,failure_reason:'upstream_failed',progress:20,display_stage:'refunded',failure_message:'Reference material count exceeds limit (maximum: 12). Reduce the number and try again.'},
]
tasks.push({...task,task_id:'video_dddddddddddddddddddddddddddddddd',storage_state:'stored',storage_due_at:time,storage_expired:true,storage_error:'target_changed',storage_size:1048576,storage_attempts:1,storage_versioned:true,retention_expires_at:retentionEnd})
const chargePositiveID='video_eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee'
const chargeZeroID='video_ffffffffffffffffffffffffffffffff'
tasks.push({...task,task_id:chargePositiveID,status:'failed',billing_state:'refunded',failure_reason:'tracking_expired',risk:true,upstream_cost:0.6})
tasks.push({...task,task_id:chargeZeroID,status:'failed',billing_state:'refunded',failure_reason:'upstream_rejected',risk:true})
tasks.push({...task,task_id:'video_11111111111111111111111111111111',storage_state:'failed',storage_error:'upload_failed',storage_attempts:5,retention_expires_at:retentionEnd})
const maximumQuota='9223372036854775807'
const positiveEvidence={checked_at:time,quota:maximumQuota,quota_per_unit:'1',amount:maximumQuota,ratio_checked_at:time,display_type:'USD'}
const zeroEvidence={checked_at:time,quota:'0'}
const diagnosticBody='<img src=x onerror="window.diagnosticExecuted=true">\n'+('ordinary parameter explanation 720P duration\n'.repeat(2000))
const diagnosticRecord={version:1,phase:'status',observed_at:time,http_status:502,headers:{'Set-Cookie':['REDACTED','REDACTED']},headers_truncated:false,redacted:true,body:diagnosticBody,body_read:'complete'}
tasks[0].has_upstream_diagnostic=true
tasks[2].has_upstream_diagnostic=true
let diagnosticMode='ok',diagnosticActive=false
const diagnosticRequests=[]
let taskListCalls=0,positiveChecks=0,zeroChecks=0,netChecks=0
let lastVideoTaskQuery

// Actual web-list contract, with maximum-length valid task IDs and Key names
// and NUMERIC(20,8) amounts. Twenty rows fill the first page; the extra row
// exercises a real cursor round trip rather than a client-only page swap.
const snapshotTime = Date.parse(time)/1000
const longKeyName = 'LongHistoricalKey'.padEnd(100,'K')
const historicKeyID = '9223372036854775807'
const stages = ['local_queued','local_timeout','not_sent_processing','confirming','accepted','generating','completed','refunded']
const videoRows = Array.from({length:21},(_,index)=>{
  const stage = stages[index] ?? 'completed'
  const billing = stage==='completed'?'charged':stage==='refunded'?'refunded':'held'
  const created = snapshotTime-(index===0?60:600+index*60)
  const amount=index===0?'999999999999.99999999':[3,7,8].includes(index)?'0.00000000':'0.70000000'
  return {
    id:'video_'+(999-index).toString(16).padStart(32,'a'),object:'video',model:'video-public',
    status:billing==='charged'?'completed':billing==='refunded'?'failed':stage==='generating'?'in_progress':'queued',
    progress:billing==='charged'?100:stage==='generating'?42:0,created_at:created,
    completed_at:billing==='held'?null:created+37,seconds:'5',resolution:'1440p',
    error:billing==='refunded'?{code:'video_generation_failed',message:'The video was not sent before the queue timeout. The frozen amount was returned. 视频排队超时，未发出，冻结金额已退回。'}:null,
    api_key_id:index===0?historicKeyID:index===2?'9007199254740997':'71',
    api_key_name:index===0?longKeyName:index===2?'':'Fixture video Key',
    api_key_deleted:index===0||index===2,billing_state:billing,
    amount,
    ...([0,6,7].includes(index)?{billing:{state:billing,maximum_amount:amount,charged_amount:index===0?null:index===6?'0.69999999':'0.00000000',refunded_amount:index===0?null:index===6?'0.00000001':'0.00000000',basis:index===6?'fixed':null,reference_seconds:null}}:{}),
    display_stage:stage,queue_position:stage==='local_queued'?7:null,can_download:billing==='charged'&&index!==10,
    retention_state:({6:'stored',8:'failed',9:'pending',10:'expired'})[index]??'legacy',
    retention_expires_at:[6,8,9].includes(index)?snapshotTime+86400:index===10?snapshotTime-60:null
  }
})
const videoListCalls=[],videoDownloadCalls=[],fixtureKeyCalls=[],fixtureMeCalls=[]
let storageConfig={enabled:false,video_storage_enabled:false,reuse_backup_s3:false,bucket:'fixture-bucket',prefix:'media/',public_base_url:'https://images.example.invalid',presign_expiry_hours:24,max_download_bytes:33554432,endpoint:'https://objects.example.invalid',region:'auto',access_key_id:'fixture-id',force_path_style:false}
let storageSaves=0,storageReads=0
let referenceMediaConfig={revision:0,enabled:false,endpoint:'https://synthetic.r2.cloudflarestorage.com',region:'auto',bucket:'fixture-media',prefix:'reference-media',access_key_id:'fixture-id',force_path_style:true,max_video_bytes:220000000,max_audio_bytes:60000000,max_batch_bytes:3000000000,max_user_bytes:4000000000,max_site_bytes:8000000000,max_user_items:60,max_site_items:1000}
const referenceMediaUsage={site_bytes:2800000000,site_items:20,active_batches:1,confirmed_bytes:60000000,confirmed_items:1,anomaly_batches:0}
let referenceMediaSaves=0,referenceMediaReads=0

let fixtureMeGate
// Synthetic binary response only; playable media validation belongs to the
// backend's isolated integration fixture. Chrome must save these exact bytes.
const videoBytes=Buffer.from('00000018667479706d703432000000006d70343269736f6d','hex')
const geminiGroup={...group,id:31,name:'Fixture Gemini group',platform:'gemini',allow_batch_image_generation:true}
const geminiKey={id:81,key:'fixture-only-placeholder',name:'Fixture Gemini Key',group_id:geminiGroup.id,group:geminiGroup,status:'active',ip_whitelist:[],ip_blacklist:[],last_used_at:null,last_used_ip:null,quota:0,quota_used:0,expires_at:null,created_at:time,updated_at:time,current_concurrency:0,rate_limit_5h:0,rate_limit_1d:0,rate_limit_7d:0,usage_5h:0,usage_1d:0,usage_7d:0}

const taskExpected=tasks.map((row,index)=>({id:row.task_id,cost:row.upstream_cost==null?'—':'¥'+row.upstream_cost.toFixed(8),profit:row.profit==null?'—':'¥'+row.profit.toFixed(8),
  storage:({0:'Stored',1:'Cleanup pending',3:'Expired: cleanup failed or needs attention',6:'Storage failed'})[index]??'Not managed',
  reason:({1:'Cleanup failed',3:'Storage target changed',6:'Upload failed'})[index]??null,versioned:row.storage_versioned}))
const page = items => ({ items, total:items.length, page:1, page_size:20, pages:1 })
let wsConfigReads=0,wsConfigSaves=0,wsGeneralSaves=0,wsConfigFailure=false
const wsDeployment={enabled:true,budget_mode:'auto',budget_bytes:3221225472,first_message_timeout_seconds:120,client_read_limit_bytes:67108864,max_ingress_connections_per_api_key:64}
let wsConfig={overrides:{enabled:null,budget_mode:'inherit',budget_bytes:null,first_message_timeout_seconds:null,client_read_limit_bytes:null,max_ingress_connections_per_api_key:null},deployment:wsDeployment,effective:{...wsDeployment},automatic_budget_bytes:3221225472,manual_budget_max_bytes:4294967296,config_state:'ready'}
let wsRuntimeReads=0
let wsRuntimeUnavailable=false
const wsDashboardStats={
  total_users:0,today_new_users:0,active_users:0,hourly_active_users:0,stats_updated_at:time,stats_stale:false,
  total_api_keys:0,active_api_keys:0,total_accounts:0,normal_accounts:0,error_accounts:0,ratelimit_accounts:0,overload_accounts:0,
  total_requests:0,total_input_tokens:0,total_output_tokens:0,total_cache_creation_tokens:0,total_cache_read_tokens:0,
  total_tokens:0,total_cost:0,total_actual_cost:0,total_account_cost:0,today_requests:0,today_input_tokens:0,
  today_output_tokens:0,today_cache_creation_tokens:0,today_cache_read_tokens:0,today_tokens:0,today_cost:0,today_actual_cost:0,
  today_account_cost:0,average_duration_ms:0,uptime:0,rpm:0,tpm:0,connection_usage:{ws_users:12,http_users:45,window_end:time}
}
let dashboardLayoutEnabled=false,dashboardGroupCount=12,dashboardSnapshotFailure=false
const dashboardReads=[]
const dashboardEvidence={candidate:process.env.CANDIDATE_SHA??process.env.GITHUB_SHA??null,passed:false,checks:[],requests:dashboardReads}
const dashboardEvidenceDir=mode ? join(root,'.local/account-avoidance',mode) : join(root,'.local/dashboard-cache-layout')
const accountCheck=mode && accountFixture({account,group,settings,mode,evidence:dashboardEvidence})
await mkdir(dashboardEvidenceDir,{recursive:true})
const dashboardGroups=Array.from({length:12},(_,i)=>({
  group_id:i+1,
  group_name:i===0?'GPT PRO 50X ultra fast8倍速分组 0.45':i===1?'GPT混合分组 0.145x':i===2?'连续英文GroupNameWithoutAnySpaces'.repeat(4):'缓存布局测试分组 '+(i+1),
  requests:i===0?123456789:(12-i)*1000,total_tokens:1000000,cost:2,actual_cost:1,
  cache_hit_rate:[95.7,0,null,100,78,97.7,95.5,82.1,90.3,96.2,50,50][i]
})).reverse()
const dashboardModels=['fixture-model-a','fixture-model-b','fixture-model-c'].map((model,i)=>({model,requests:30-i*10,total_tokens:3000000-i*1000000,input_tokens:1000,output_tokens:1000,cache_creation_tokens:0,cache_read_tokens:1000,actual_cost:3-i,cost:4-i,account_cost:1}))
function dashboardRangeTag(params){
  return '[group-window:'+(params.start_time?'recent-'+((Date.parse(params.end_time)-Date.parse(params.start_time))/60000):params.start_date+'_'+params.end_date)+']'
}
function dashboardSnapshot(params){
  const start=params.get('start_time')??params.get('start_date')+'T00:00:00Z'
  const range=Object.fromEntries(params)
  return {stats:wsDashboardStats,generated_at:new Date().toISOString(),models:dashboardModels,groups:dashboardGroups.filter(g=>g.group_id<=dashboardGroupCount).map(g=>g.group_id===1?{...g,group_name:g.group_name+' '+dashboardRangeTag(range)}:g),
    trend:[{date:start,requests:100,total_tokens:5000000,input_tokens:1000000,output_tokens:500000,cache_creation_tokens:0,cache_read_tokens:3500000,cost:5,actual_cost:4,account_cost:3,image_tokens:1000000,video_tokens:500000,image_requests:5,video_requests:2}],
    pricing_anomalies:{as_of:time,timezone:'UTC',today:{date:'2026-11-29',items:[{pricing_model:'fixture-missing-price',group_id:11,group_name:'Fixture group',count:3,last_seen:time}]},yesterday:{date:'2026-11-28',items:[]}}}
}
const runningReads=[]
let runningFixtureEnabled=false
const runningRows=[
  { execution_id:'1', user_id:34, user_name:'Running fixture user', api_key_id:23, api_key_name:'Fixture Key name', group_id:11, group_name:'Video group', account_id:21, account_name:'Video provider account', platform:'openai', requested_model:'public-running-model', upstream_model:'actual-running-model', started_at:new Date(Date.now()-65000).toISOString(), kind:'request' },
  { execution_id:'2', user_id:35, user_name:'Other fixture user', api_key_id:24, api_key_name:'Other Key name', group_id:12, group_name:'Other group', account_id:21, account_name:'Video provider account', platform:'openai', requested_model:'other-model', upstream_model:'other-model', started_at:new Date(Date.now()-30000).toISOString(), kind:'request' }
]
const changes = []
const catalogGroup={id:11,name:'Video group',status:'active',sort_order:1}
let catalogNote='Fixture recommendation'
let catalogUpdated='2026-12-02T00:00:00Z'
let catalogReads=0,catalogWrites=0
const catalogOfficialKey='720p/5/15/false/per_output_second/'
let catalogOfficial=null
const catalogModels=(admin=false)=>{
 const combo={resolution:'720p',seconds:{min:5,max:15},references:{max_images:9,max_videos:0,max_audios:0,max_total:9,min_videos:0},price:{amount:0.53,unit:'per_output_second'}}
 const model={id:'video-'+ 'long-model-'.repeat(7),video:{protocol:'openai_video_relay',operations:['create','status','download','list'],max_create_body_bytes:67108864,presentation:{note:catalogNote,rank:1},combinations:[combo]}}
 if(admin){model.official_slots=[{combination_index:0,key:catalogOfficialKey}];if(catalogOfficial)model.official_comparisons=[{combination_index:0,...catalogOfficial,discount:5}]}
 else if(catalogOfficial){
  model.video.combinations.push({...combo,resolution:'1080p',price:{...combo.price,amount:.6}})
  model.official_comparisons=[{combination_index:0,...catalogOfficial,discount:5},{combination_index:1,amount:1.1}]
 }
 return [model]
}
const catalogPresentation=()=>({[catalogModels()[0].id]:{note:catalogNote,rank:1,...(catalogOfficial?{official_comparisons:{[catalogOfficialKey]:catalogOfficial}}:{})}})

let quoteReads=0
let detailQuoteReads=0
const pricingPreviews = []
const geminiQuickTests = []
let whitelistFixture = null
let whitelistFixtureEnabled = false
let whitelistFixtureStarts = 0
let whitelistFixtureStops = 0
let whitelistFixtureSyncs = 0
const whitelistFixtureModels = Array.from({length:13},(_,i)=>'gemini-fixture-'+i)
const whitelistFixtureCandidate = 'gemini-synced-' + 'unbroken'.repeat(16)
function endWhitelistFixture(cancelled=false) {
  const old=whitelistFixture.plan.batch
  const models=old.models.map((row,i)=>({...row,status:cancelled?(i<10?'success':'pending'):i===0?'success':i===1?'failure':'unknown',
    attempts:cancelled||i!==1?[]:[{status:'failure',actual_model:row.model,elapsed_ms:20,finished_at:'2026-12-05T00:00:00Z'},{status:'failure',actual_model:row.model,elapsed_ms:20,finished_at:'2026-12-05T00:02:00Z'}]}))
  whitelistFixture={...whitelistFixture,plan:{...whitelistFixture.plan,enabled:false,batch:undefined},result:{id:whitelistFixtureStarts,plan_id:71,status:cancelled?'unknown':'failed',batch:{...old,models,cancelled},started_at:old.started_at,finished_at:new Date().toISOString()},applicable:!cancelled,remove_models:cancelled?[]:[whitelistFixtureModels[1]],scope_revision:'browser-scope',apply_reason:cancelled?'cancelled':undefined}
}

const mime = {'.html':'text/html','.js':'text/javascript','.css':'text/css','.svg':'image/svg+xml','.png':'image/png','.woff2':'font/woff2','.json':'application/json'}
const server = createServer(async(req,res)=>{
  try {
    const requestURL = new URL(req.url,'http://127.0.0.1')
    if(dashboardLayoutEnabled&&requestURL.pathname.startsWith('/api/'))dashboardReads.push({path:requestURL.pathname,params:Object.fromEntries(requestURL.searchParams),query:[...requestURL.searchParams],method:req.method,at:Date.now()})
    const path = requestURL.pathname
    if(diagnosticActive&&path.startsWith('/api/'))diagnosticRequests.push({path,method:req.method,params:Object.fromEntries(requestURL.searchParams)})
    if (accountCheck && path.startsWith('/api/v1/') && await accountCheck.respond(requestURL, req, res)) return
    if(path.startsWith('/api/v1/')){
      let data = {}
      if(req.method==='POST' && path==='/api/v1/admin/accounts/video-pricing-preview'){
        let raw='';for await(const chunk of req)raw+=chunk
        const input=JSON.parse(raw);pricingPreviews.push(input)
        assert(JSON.stringify(Object.keys(input).sort())===JSON.stringify(['base_url','conversion_factor','models','openai_videos','proxy_id']),'preview only selected credential-free draft')
        assert(input.base_url===account.credentials.base_url&&input.proxy_id===null&&input.conversion_factor==='2','preview pricing destination and conversion')
        assert(JSON.stringify(input.models)===JSON.stringify(['provider-video','provider-video-alt']),'preview models')
        assert(Object.keys(input.openai_videos.model_overrides).length===2,'preview selected overrides only')
        const spec={resolutions:['1440p'],min_seconds:5,max_seconds:10,default_seconds:10,allowed_seconds:[5,10]}
        data={upstream_groups:['default'],upstream_group:'default',group_ratio:'1',conversion_factor:'2',fetched_at:time,rows:[
          {model:'provider-video',spec,old_cost_rules:[rule(0.6)],cost_inherited:false,segments:[],reason:'unsupported_pricing'},
          {model:'provider-video-alt',spec,old_cost_rules:[rule(0.6)],cost_inherited:true,
            segments:[{resolution:'1440p',min_seconds:5,max_seconds:10,final_model:'provider-video-alt',unit:'per_item',upstream_price:'0.8',price:1.6}],
            cost_rules:[{...rule(1.6),max_seconds:10}],removed_cost_rules:[rule(0.6)]}
        ]}
      }else if(whitelistFixtureEnabled && req.method==='POST' && path==='/api/v1/admin/accounts/21/models/sync-upstream'){
        whitelistFixtureSyncs++
        data={models:[whitelistFixtureCandidate]}
      }else if(whitelistFixtureEnabled && req.method==='POST' && path==='/api/v1/admin/accounts/21/whitelist-test-run/draft'){
        let raw=''
        for await(const chunk of req)raw+=chunk
        const input=JSON.parse(raw)
        const saved=Object.keys(account.credentials.model_mapping).filter(model=>model!=='gemini-fixture-2')
        assert(input.concurrency===10,'draft batch uses the configured concurrency')
        assert(JSON.stringify(input.models)===JSON.stringify([...saved.map(model=>({model})),{model:whitelistFixtureCandidate,preview_protocol:''}]),'draft start must include only current selections in order')
        whitelistFixtureStarts++
        const batch={run_id:'browser-draft',draft:true,started_at:new Date().toISOString(),concurrency:10,cancelled:false,
          models:input.models.map(({model})=>({model,status:'success',attempts:[{status:'success',actual_model:model,elapsed_ms:20,finished_at:time}]}))}
        whitelistFixture={...whitelistFixture,result:{...whitelistFixture.result,batch},applicable:false,remove_models:[],apply_reason:'stale'}
        data=whitelistFixture
      }else if(whitelistFixtureEnabled && path==='/api/v1/admin/accounts/21/whitelist-test-run'){
        if(req.method==='POST'){
          let raw='';for await(const chunk of req)raw+=chunk
          const input=JSON.parse(raw)
          assert(input.concurrency===10,'whitelist must freeze the configured concurrency')
          if(!whitelistFixture?.plan?.enabled){
            whitelistFixtureStarts++
            const batch={run_id:'browser-run-'+whitelistFixtureStarts,started_at:new Date().toISOString(),concurrency:10,cancelled:false,models:whitelistFixtureModels.map((model,i)=>({model,status:i<10?'running':'pending'}))}
            whitelistFixture={plan:{id:71,account_id:21,enabled:true,batch,next_run_at:new Date(Date.now()+360000).toISOString()},result:null,applicable:false,remove_models:[],apply_reason:'running',testable_models:whitelistFixtureModels}
          }
        }
        data=whitelistFixture??{plan:null,result:null,applicable:false,remove_models:[],testable_models:whitelistFixtureModels}
      }else if(whitelistFixtureEnabled && req.method==='POST' && path==='/api/v1/admin/accounts/21/whitelist-test-run/cancel'){
        let raw='';for await(const chunk of req)raw+=chunk
        const input=JSON.parse(raw)
        assert(input.run_id===whitelistFixture.plan.batch.run_id,'stop must bind the visible round')
        whitelistFixtureStops++
        whitelistFixture.plan.batch.cancelled=true
        whitelistFixture.plan.batch.stop_reason='user_requested'
        data=whitelistFixture
      }else if(req.method==='POST' && path==='/api/v1/admin/accounts/21/test' && account.platform==='gemini'){
        let raw='';for await(const chunk of req)raw+=chunk
        const input=JSON.parse(raw)
        geminiQuickTests.push(input)
        if(whitelistFixtureEnabled && input.preview_model===whitelistFixtureCandidate){
          res.setHeader('content-type','text/event-stream')
          for(const event of [{type:'test_start',model:input.preview_model},{type:'content',text:'fixture'},{type:'test_complete',success:true}]){
            res.write('data: '+JSON.stringify(event)+'\n\n')
          }
          res.end()
          return
        }
        assert(input.model_id==='public-flash'&&['channel-A','channel-B'].includes(input.mapping_target),'quick test must identify saved exact target')
        res.setHeader('content-type','text/event-stream')
        res.write('data: '+JSON.stringify({type:'test_start',model:input.mapping_target})+'\n\n')
        await sleep(input.mapping_target==='channel-A'?120:30)
        res.end('data: '+JSON.stringify(input.mapping_target==='channel-A'?{type:'error',error:'No available channel'}:{type:'test_complete',success:true})+'\n\n')
        return
      }else if(req.method==='POST' && path==='/api/v1/admin/accounts'){
        let raw='';for await(const chunk of req)raw+=chunk
        const input=JSON.parse(raw);changes.push({kind:'createdAccount',input})
        data={...accountDetail(),...input,id:22,credentials_status:{has_api_key:true}}
      }else if(req.method==='POST' && path==='/api/v1/admin/accounts/bulk-update'){
        let raw='';for await(const chunk of req)raw+=chunk
        const input=JSON.parse(raw);changes.push({kind:'bulkCapabilities',input})
        assert(JSON.stringify(input.account_ids)===JSON.stringify([21]),'append must keep the selected target')
        assert(JSON.stringify(Object.keys(input).sort())===JSON.stringify(['account_ids','add_openai_capabilities']),'append must not send replacement or other fields')
        account.credentials.openai_capabilities=[...new Set([...account.credentials.openai_capabilities,...input.add_openai_capabilities])]
        data={success:1,failed:0,success_ids:[21],results:[{account_id:21,success:true}]}
      }else if(req.method==='PUT' && path==='/api/v1/admin/accounts/21'){
        let raw='';for await(const chunk of req)raw+=chunk
        const input=JSON.parse(raw);changes.push({kind:'account',input})
        account={...account,...input,credentials:{...account.credentials,...structuredClone(input.credentials)}}
        // The real account update treats a nonpositive load factor as clearing
        // it, and the read DTO omits the resulting nil value.
        if(Object.hasOwn(input,'load_factor')&&input.load_factor<=0)delete account.load_factor
        const v=account.credentials.openai_videos
        for(const row of Object.values(v?.model_overrides??{})){
          const allowed=row.allowed_seconds??v.allowed_seconds
          if(allowed?.length){if(Object.hasOwn(row,'min_seconds'))row.min_seconds=allowed[0];if(Object.hasOwn(row,'max_seconds'))row.max_seconds=allowed.at(-1)}
        }
        data={...accountDetail(),video_price_warnings:[warning]}
      }else if(req.method==='PUT' && path==='/api/v1/admin/groups/11'){
        let raw='';for await(const chunk of req)raw+=chunk
        const input=JSON.parse(raw);changes.push({kind:'group',input})
        group={...group,...input};data={...group,video_price_warnings:[warning]}
      }else if(path==='/api/v1/settings/public')data=settings
      else if(path==='/api/v1/auth/me'){
        if(fixtureUser.role==='user')assert(req.headers.authorization==='Bearer '+fixtureSession,'unexpected ordinary fixture auth/me request')
        fixtureMeCalls.push(fixtureUser.id)
        if(fixtureMeGate)await fixtureMeGate
        data=fixtureUser
      }
      else if(path==='/api/v1/user/video-models'&&req.method==='GET'){
        catalogReads++
        data={groups:[{...catalogGroup,models:catalogModels()}]}
      }else if(path==='/api/v1/admin/video-models'&&req.method==='GET'){
        catalogReads++
        data={groups:[catalogGroup],selected:{...catalogGroup,models:catalogModels(true),updated_at:catalogUpdated,rate_multiplier:1,video_rate_independent:false,enabled:true,
 price_warning_margin_percent:50,cost_unavailable:false,
 model_costs:{[catalogModels()[0].id]:{lines:[{account_id:21,account_name:'Fixture supply',base_model:'provider-video',cost_rules:[rule(.2)],reference_upstream_limits:null}],combinations:[[{account_id:21,cost:{unit:'per_output_second',min:.2,max:.2},margin_percent:165,reference_cost_per_second:null,reference_margin_percent:null,cost_reason:''}]]}},
 issues:[{kind:'no_route',model:'old-video-price-card',price_card_index:0,lines:[],sources:[]}],
 price_cards:[{...group.model_pricing[0],models:['old-video-price-card']}],presentation:catalogPresentation()}}
      }else if(path==='/api/v1/admin/groups/11'&&req.method==='PATCH'){
        let raw='';for await(const chunk of req)raw+=chunk
        const input=JSON.parse(raw);catalogWrites++
        assert(input.expected_updated_at===catalogUpdated,'catalog save must use the observed timestamp')
        if(input.video_presentation_patch.notes)catalogNote=Object.values(input.video_presentation_patch.notes)[0]
        if(input.video_presentation_patch.official_comparisons){
         const values=input.video_presentation_patch.official_comparisons[catalogModels()[0].id]
         assert(JSON.stringify(values)===JSON.stringify({[catalogOfficialKey]:{amount:1.06}}),'official comparison must save only the official amount for this tier')
         catalogOfficial=values[catalogOfficialKey]
        }
        catalogUpdated=new Date(Date.parse(catalogUpdated)+60_000).toISOString()
        data={id:11,updated_at:catalogUpdated,video_presentation:catalogPresentation()}
      }
      else if(path==='/api/v1/user/video-tasks'&&req.method==='GET'){
        assert(req.headers.authorization==='Bearer '+fixtureSession&&req.headers['x-user-ui-request']==='1','unexpected web video list headers')
        const filters=Object.fromEntries(requestURL.searchParams)
        videoListCalls.push(filters)
        assert(filters.limit==='20'&&['active','all'].includes(filters.view),'unexpected video list filters')
        const scoped=videoRows.filter(row=>!filters.api_key_id||row.api_key_id===filters.api_key_id)
        const anchor=filters.after?scoped.find(row=>row.id===filters.after):null
        assert(!filters.after||anchor,'unexpected cursor')
        const candidates=scoped.filter(row=>(filters.view==='all'||row.billing_state==='held')&&(!filters.task_id||row.id===filters.task_id)&&(!anchor||row.created_at<anchor.created_at))
        const items=candidates.slice(0,20)
        data={items,has_more:candidates.length>20,next_after:candidates.length>20?items.at(-1).id:null,server_time:snapshotTime}
      }else if(path.startsWith('/api/v1/user/video-tasks/')&&path.endsWith('/content')&&req.method==='GET'){
        const id=path.split('/')[5]
        assert(req.headers.authorization==='Bearer '+fixtureSession&&req.headers['x-user-ui-request']==='1'&&!req.headers.range,'unexpected web download headers')
        assert(videoRows.some(row=>row.id===id&&row.can_download),'unexpected download request')
        videoDownloadCalls.push(id)
        if(id===videoRows[9].id){
          res.statusCode=410
          res.setHeader('content-type','application/json')
          res.end(JSON.stringify({code:410,message:'The video has exceeded its 7-day retention period. 视频已超过7天保留期。'}));return
        }
        res.setHeader('content-type','video/mp4')
        res.setHeader('content-disposition',`attachment; filename="${id}.mp4"`)
        res.setHeader('cache-control','private,no-store')
        res.end(videoBytes);return
      }else if(fixtureUser.role==='user'&&path==='/api/v1/keys'){
        fixtureKeyCalls.push({userID:fixtureUser.id,...Object.fromEntries(requestURL.searchParams)})
        data={...page([{...geminiKey,user_id:fixtureUser.id}]),page_size:Number(requestURL.searchParams.get('page_size')||20)}
      }else if(fixtureUser.role==='user'&&path==='/api/v1/groups/available')data=[geminiGroup]
      else if(fixtureUser.role==='user'&&path==='/api/v1/usage/dashboard/api-keys-usage')data={stats:{}}
      else if(runningFixtureEnabled&&path==='/api/v1/admin/groups/capacity-summary')data=[{group_id:11,concurrency_used:1,concurrency_max:8,sessions_used:0,sessions_max:0,rpm_used:0,rpm_max:0}]
      else if(runningFixtureEnabled&&path==='/api/v1/admin/usage/running'){
        const params=Object.fromEntries(requestURL.searchParams);runningReads.push(params)
        const rows=runningRows.filter(row=>['group_id','account_id','api_key_id','user_id','platform'].every(key=>!params[key]||String(row[key])===params[key]))
        data={items:rows,total:rows.length,page:1,page_size:Number(params.page_size||50),pages:rows.length?1:0,available:true,scope:'instance',collected_at:new Date().toISOString(),summary:{running_count:rows.length,user_count:rows.length,oldest_started_at:rows[0]?.started_at??null}}
      }else if(runningFixtureEnabled&&path==='/api/v1/admin/usage')data=page([])
      else if(path==='/api/v1/admin/accounts'){
        assert(!requestURL.searchParams.has('include_video_pricing_comparison'),'unused account list quote projection')
        data=page([accountDetail()])
        if(runningFixtureEnabled&&requestURL.searchParams.get('include_running')==='1'){
          const scoped=requestURL.searchParams.get('group')==='11'
          data={...data,group_running_count:scoped?1:null,running_available:true,running_collected_at:new Date().toISOString(),items:data.items.map(a=>({...a,current_concurrency:2,concurrency:8,running_summary:{count:scoped?1:2,models:[{model:'public-running-model',count:1},...(!scoped?[{model:'other-model',count:1}]:[])],other_model_count:0,oldest_started_at:runningRows[0].started_at}}))}
        }
      }
      else if(path==='/api/v1/admin/accounts/21'){
        const includeQuote=requestURL.searchParams.has('include_video_pricing_comparison')
        if(includeQuote)detailQuoteReads++
        assert(fixtureUser.run_mode!=='simple'||!includeQuote,'simple account detail must not fetch video quotes')
        data=accountDetail(includeQuote)
      }
      else if(path==='/api/v1/admin/groups/all'){
        if(requestURL.searchParams.has('include_video_pricing_comparison'))quoteReads++
        data=[requestURL.searchParams.has('include_video_pricing_comparison')?{...group,video_pricing_comparison:quote()}:group]
      }
      else if(path==='/api/v1/admin/groups')data=page([group])
      else if(path==='/api/v1/admin/groups/11')data=group
      else if(path==='/api/v1/admin/backups/image-storage'&&req.method==='GET'){
        storageReads++
        data={config:storageConfig,secret_configured:true}
      }else if(path==='/api/v1/admin/backups/image-storage'&&req.method==='PUT'){
        let raw='';for await(const chunk of req)raw+=chunk
        const input=JSON.parse(raw)
        assert(input.enabled===false&&input.bucket===storageConfig.bucket&&input.access_key_id===storageConfig.access_key_id&&input.secret_access_key==='','storage save changed original image or credentials fields')
        assert(typeof input.video_storage_enabled==='boolean','video switch missing')
        storageSaves++
        storageConfig={...storageConfig,video_storage_enabled:input.video_storage_enabled}
        data=storageConfig
      }else if(path==='/api/v1/admin/backups/reference-media'&&req.method==='GET'){
        referenceMediaReads++;data={config:referenceMediaConfig,secret_configured:true,usage:referenceMediaUsage}
      }else if(path==='/api/v1/admin/backups/reference-media'&&req.method==='PUT'){
        let raw='';for await(const chunk of req)raw+=chunk
        const input=JSON.parse(raw)
        assert(input.revision===referenceMediaConfig.revision&&!['endpoint','region','bucket','prefix','access_key_id','secret_access_key','force_path_style'].some(k=>k in input)&&['max_video_bytes','max_audio_bytes','max_batch_bytes','max_user_bytes','max_site_bytes','max_user_items','max_site_items'].every(k=>input[k]===referenceMediaConfig[k]),'reference media save lost exact values or duplicated connection settings')
        referenceMediaSaves++
        referenceMediaConfig={...referenceMediaConfig,enabled:input.enabled,revision:input.revision+1}
        data={config:referenceMediaConfig,secret_configured:true,usage:referenceMediaUsage}
      }else if(path==='/api/v1/admin/backups/s3-config')data={}
      else if(path==='/api/v1/admin/backups/schedule')data={enabled:false,retain_days:14,retain_count:10,cron_expr:'0 2 * * *'}
      else if(path==='/api/v1/admin/backups')data=page([])
      else if(path==='/api/v1/admin/payment/providers')data=[]
      else if(path==='/api/v1/admin/video-tasks'){
        taskListCalls++
        lastVideoTaskQuery=new URLSearchParams(requestURL.searchParams)
        if(requestURL.searchParams.get('include_upstream_diagnostic')==='true'){
          res.setHeader('Cache-Control','no-store')
          if(diagnosticMode==='delay')await new Promise(resolve=>setTimeout(resolve,700))
          if(diagnosticMode==='401'||diagnosticMode==='failure'){
            res.statusCode=diagnosticMode==='401'?401:503;res.setHeader('content-type','application/json');res.end(JSON.stringify({code:res.statusCode,message:'fixture diagnostic failure'}));return
          }
          const row=tasks.find(item=>item.task_id===requestURL.searchParams.get('task_id'))
          data=page(diagnosticMode==='missing'?[]:row?[{...row,...(diagnosticMode==='corrupt'?{upstream_diagnostic_unreadable:true}:diagnosticMode==='empty'?{}:{upstream_diagnostic:diagnosticRecord})}]:[])
          res.setHeader('content-type','application/json');res.end(JSON.stringify({code:0,message:'ok',data}));return
        }
        const filter=requestURL.searchParams.get('billing_check')
        data=page(tasks.filter(row=>(requestURL.searchParams.get('risk_only')!=='true'||row.risk)&&(!filter||row.billing_check?.state===filter||row.billing_check?.flags?.includes(filter))))
      }else if(req.method==='POST'&&path.startsWith('/api/v1/admin/video-tasks/')&&path.endsWith('/check-upstream-charge')){
        const id=path.split('/')[5]
        const row=tasks.find(row=>row.task_id===id)
        if(requestURL.searchParams.get('kind')==='net_v1'&&row?.billing_check){
          netChecks++;row.billing_check={...row.billing_check,state:'alert',flags:['changed_after_settlement']};data={outcome:'confirmed',risk:row.risk,billing_check:row.billing_check}
        }else if(id===chargePositiveID){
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
      else if(path==='/api/v1/admin/dashboard/snapshot-v2'){
        if(dashboardLayoutEnabled&&dashboardSnapshotFailure){res.statusCode=503;res.setHeader('content-type','application/json');res.end(JSON.stringify({code:503,message:'Fixture snapshot unavailable'}));return}
        data=dashboardLayoutEnabled?dashboardSnapshot(requestURL.searchParams):{stats:wsDashboardStats,trend:[],models:[],groups:[],generated_at:time}
      }
      else if(dashboardLayoutEnabled&&path==='/api/v1/admin/dashboard/user-breakdown')data={users:[{user_id:2,email:'layout-user@example.invalid',requests:3,total_tokens:1000,actual_cost:1,cost:2,account_cost:0.5}]}
      else if(path==='/api/v1/admin/dashboard/users-ranking')data={ranking:[],total_users:0,total_requests:0,total_tokens:0,total_actual_cost:0}
      else if(path==='/api/v1/admin/dashboard/ws-ingress-runtime'){
        wsRuntimeReads++
        if(wsRuntimeUnavailable){res.statusCode=503;res.setHeader('content-type','application/json');res.end(JSON.stringify({code:503,message:'Runtime unavailable'}));return}
        data={sampled_at:time,enabled:true,config_state:'ready',budget_total_bytes:3221225472,budget_used_bytes:12582912,
          ws_budget_limit_bytes:1610612736,ws_budget_used_bytes:12582912,open_connections:12,waiting_first_message:12,ws_budget_denied_total:0}
      }
      else if(path.includes('/proxies'))data=[]
      else if(path.endsWith('/today-stats'))data={requests:0,input_tokens:0,output_tokens:0,actual_cost:0,total_cost:0,standard_cost:0}
      else if(path.endsWith('/live-capability'))data={supported:false}
      else if(path==='/api/v1/admin/settings/ws-ingress'&&req.method==='PUT'){
        wsConfigSaves++
        let raw='';for await(const chunk of req)raw+=chunk
        const overrides=JSON.parse(raw)
        if(wsConfigFailure){res.statusCode=500;res.setHeader('content-type','application/json');res.end(JSON.stringify({code:500,message:'fixture save failure'}));return}
        const effective={...wsDeployment,...Object.fromEntries(Object.entries(overrides).filter(([k,v])=>v!==null&&k!=='budget_mode'))}
        if(overrides.budget_mode==='manual')effective.budget_mode='manual'
        wsConfig={...wsConfig,overrides,effective}
        data=wsConfig
      }
      else if(path==='/api/v1/admin/settings/admin-api-keys' || path==='/api/v1/admin/settings/admin-api-keys/browser-operator'){
        if(req.method==='GET')data={items:operatorKeys,permissions:operatorCatalog}
        else {
          let raw='';for await(const chunk of req)raw+=chunk
          const input=JSON.parse(raw);operatorKeyWrites.push(structuredClone(input))
          const item={...input,id:'browser-operator',key_prefix:'synthetic',created_by:user.id,created_at:time,updated_at:time,allowed_ips:input.allowed_ips??[]}
          operatorKeys=[item]
          data=req.method==='POST'?{key:'synthetic-browser-operator-only',item}:item
        }
      }
      else if(path==='/api/v1/admin/settings'){
        if(req.method==='PUT')wsGeneralSaves++;else wsConfigReads++
        data={...settings,ws_ingress_config:wsConfig}
        if(accountCheck?.rules && req.method==='GET')data.upstream_failure_rules=accountCheck.rules
      }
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
  const bootstrapScript=await send('Page.addScriptToEvaluateOnNewDocument',{source:'if(location.origin==='+JSON.stringify(base)+'){localStorage.setItem("auth_token",'+JSON.stringify(fixtureSession)+'); localStorage.setItem("auth_user",'+JSON.stringify(JSON.stringify(user))+');localStorage.setItem("sub2api_locale","en");localStorage.setItem("theme","light");localStorage.setItem("admin_guide_1_admin_v4_interactive","true");}'})
  async function navigate(path,selector){
    const previousDocument=await evaluate('performance.timeOrigin')
    await send('Page.navigate',{url:base+path})
    await until(()=>evaluate('performance.timeOrigin!=='+JSON.stringify(previousDocument)+'&&!!document.querySelector('+JSON.stringify(selector)+')'),'page did not render '+path+' '+selector,30000)
  }
  const rowText=(selector,text)=>evaluate('document.querySelector('+JSON.stringify(selector)+')?.textContent.includes('+JSON.stringify(text)+')')
  async function click(selector){
    await until(()=>evaluate('!!document.querySelector('+JSON.stringify(selector)+')'),'missing '+selector)
    await evaluate('document.querySelector('+JSON.stringify(selector)+').click()')
  }
  async function setInput(selector,value){
    await evaluate('(()=>{const e=document.querySelector('+JSON.stringify(selector)+');if(!e)throw new Error("missing input");e.value='+JSON.stringify(value)+';e.dispatchEvent(new Event("input",{bubbles:true}));e.dispatchEvent(new Event("change",{bubbles:true}));})()')
  }
  if (accountCheck) {
    await checkAccountAvoidance({fixture:accountCheck,send,evaluate,navigate,click,setInput,until,sleep,dist,output:dashboardEvidenceDir})
  } else {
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
            const original=row?.querySelector('[data-testid="video-original-query-id"]')
            const records=row?.querySelector('[data-testid="video-status-ids"]')
            if(original?.textContent.trim()!=="fixture-task")amounts.push(expected.id+": original query ID")
            if(expected.id===${JSON.stringify(task.task_id)}){
              const billing=row?.querySelector('[data-testid="video-task-billing"]');if(!billing||!["¥0.70000000","¥0.69999999","¥0.00000001"].every(value=>billing.textContent.includes(value)))amounts.push(expected.id+": billing precision")
              const idRecord=records?.querySelector('[data-testid="video-status-id-id"]')
              const taskRecord=records?.querySelector('[data-testid="video-status-id-task_id"]')
              if(!idRecord?.textContent.includes(${JSON.stringify(statusRecordFirst)})||!idRecord.textContent.includes(${JSON.stringify(statusRecordLatest)})||!taskRecord?.textContent.includes(${JSON.stringify(statusTaskRecord)})||taskRecord.querySelector('[data-testid="video-status-id-latest"]')||records?.querySelectorAll('[data-testid="video-status-id-first"]').length!==2)amounts.push(expected.id+": status record history")
            }else if(records)amounts.push(expected.id+": unexpected status record")
            const storage=row?.querySelector('[data-testid="video-task-storage"]')
            if(!storage||storage.querySelector('[data-testid="video-storage-state"]')?.textContent.trim()!==expected.storage||expected.reason&&storage.querySelector('[data-testid="video-storage-reason"]')?.textContent.trim()!==expected.reason||!!storage.querySelector('[data-testid="video-storage-versioned"]')!==expected.versioned)amounts.push(expected.id+": storage")
            if(expected.id===${JSON.stringify(chargePositiveID)}&&(!charge?.textContent.includes(${JSON.stringify(maximumQuota)})||!amount?.textContent.includes(${JSON.stringify(maximumQuota)})||!checkButton))amounts.push(expected.id+": exact verified consumption")
            if(expected.id===${JSON.stringify(chargeZeroID)}&&(!charge?.textContent.includes("No upstream charge in the verified record")||!checkButton||amount))amounts.push(expected.id+": zero evidence")
            if(row&&!${expectedDesktop}){
              const card=row.getBoundingClientRect()
              if(card.left<r.left-2||card.right>r.right+2||row.scrollWidth>row.clientWidth+2)outside.push(expected.id+": card")
              for(const cell of [cost,profit,charge,amount,checkButton,storage,original,records]){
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
  // Reuse the same isolated real browser and fixture API. This matrix tests
  // the new group → account → running-detail → usage path, not video behavior.
  runningFixtureEnabled=true
  await navigate('/admin/groups','[data-testid="group-running-count"]')
  await until(()=>evaluate(`document.querySelector('[data-testid="group-running-count"]')?.textContent.replace(/\\s/g,'') === '1/8'`),'group must show actual scoped count / existing shared capacity')
  assert(await evaluate(`document.querySelector('[data-testid="group-running-count"] .bg-yellow-100') !== null`),'active group capacity must be yellow')
  await click('[data-testid="group-view-accounts"]')
  await until(()=>evaluate('location.pathname==="/admin/accounts"&&new URLSearchParams(location.search).get("group_id")==="11"'),'group account link lost scope')
  await until(()=>rowText('[data-testid="account-group-running-count"]','1'),'account group total missing')
  await until(()=>evaluate(`document.querySelector('[data-testid="account-running-count"]')?.textContent.replace(/\\s/g,'') === '1/8'`),'account scoped count / capacity missing')
  await click('[data-testid="account-running-count"]')
  await until(()=>rowText('[data-testid="running-requests-panel"]','actual-running-model'),'actual model not rendered')
  assert(!(await rowText('[data-testid="running-requests-panel"]','Other fixture user')),'other group leaked into account detail')
  assert(runningReads.at(-1).group_id==='11'&&runningReads.at(-1).account_id==='21','account detail lost group/account intersection')
  await click('[data-testid="running-open-usage"]')
  await until(()=>evaluate('location.pathname==="/admin/usage"&&new URLSearchParams(location.search).get("tab")==="running"'),'usage running link did not open')
  await until(()=>rowText('[data-testid="running-requests-panel"]','Running fixture user'),'running usage tab did not render')
  assert(runningReads.at(-1).group_id==='11'&&runningReads.at(-1).account_id==='21','usage URL lost full scope')
  for(const width of [1440,390]){
    await send('Emulation.setDeviceMetricsOverride',{width,height:850,deviceScaleFactor:1,mobile:false})
    await sleep(350)
    const layout=await evaluate(`(()=>{const root=document.querySelector('[data-testid="running-requests-panel"]');return {visible:!!root&&root.getBoundingClientRect().width>0,overflow:document.documentElement.scrollWidth>innerWidth+2,text:root?.textContent||''}})()`)
    assert(layout.visible&&!layout.overflow&&layout.text.includes('public-running-model'),'running page not readable at '+width)
  }
  const beforeIntervalChange=runningReads.length
  await setInput('[data-testid="running-refresh-interval"]','5')
  await until(()=>runningReads.length>beforeIntervalChange,'manual refresh interval not applied')
  await setInput('[data-testid="running-refresh-interval"]','0')
  const pausedReads=runningReads.length
  await sleep(5500)
  assert(runningReads.length===pausedReads,'paused running page sent a periodic request')
  await evaluate('localStorage.setItem("account-filter-values",JSON.stringify({default_group:"99"}))')
  await navigate('/admin/usage?tab=running&platform=openai','[data-testid="running-requests-panel"]')
  await until(()=>rowText('[data-testid="running-requests-panel"]','Other fixture user'),'direct platform link incorrectly applied saved default group')
  assert(!runningReads.at(-1).group_id&&runningReads.at(-1).platform==='openai','platform link lost scope')
  await click('[data-testid="usage-detail-tab"]')
  await until(()=>evaluate(`!document.querySelector('[data-testid="running-requests-panel"]')`),'history tab did not unmount running panel')
  await evaluate('localStorage.removeItem("account-filter-values")')
  await send('Emulation.setDeviceMetricsOverride',{width:1440,height:1100,deviceScaleFactor:1,mobile:false})
  await navigate('/admin/accounts','[data-testid="account-running-count"]')
  await until(()=>evaluate(`document.querySelector('[data-testid="account-running-count"]')?.textContent.replace(/\\s/g,'') === '2/8' && !document.querySelector('[data-testid="account-running-count"]').disabled`),'unscoped account must expose original slot capacity as detail button')
  assert(await evaluate(`(()=>{const badge=document.querySelector('[data-testid="account-running-count"]');const cell=badge.closest('td');return !!cell&&cell.querySelectorAll('[data-testid="account-running-count"]').length===1&&!cell.textContent.includes('Current requests')&&cell.textContent.includes('public-running-model')&&cell.textContent.includes('Longest running')&&!!badge.querySelector('.bg-yellow-100')})()`),'unscoped account capacity duplicated the count or lost its model/time/active styling')
  await click('[data-testid="account-running-count"]')
  await until(()=>rowText('[data-testid="running-requests-panel"]','Other fixture user'),'unscoped account detail did not include both groups')
  assert(runningReads.at(-1).account_id==='21'&&!runningReads.at(-1).group_id,'unscoped account detail lost account scope or inherited group')
  runningFixtureEnabled=false
  console.log('PASS administrator current requests browser: group and account scope, actual model/user, running link, desktop/narrow viewport, pause, direct platform scope and historical tab')
  await send('Emulation.setDeviceMetricsOverride',{width:1440,height:1100,deviceScaleFactor:1,mobile:false})
  // Real pointer events and the actual built dashboard, with no production traffic.
  await send('Input.dispatchMouseEvent',{type:'mouseMoved',x:2,y:2})
  await navigate('/admin/dashboard','[data-testid="ws-runtime-trigger"]')
  await sleep(300)
  assert(wsRuntimeReads===0,'dashboard first screen requested WS runtime')
  const runtimeTrigger='[data-testid="ws-runtime-trigger"]'
  const runtimePanel='[data-testid="ws-runtime-panel"]'
  async function hoverWSRuntime(){
    const point=await evaluate(`(()=>{const e=document.querySelector(${JSON.stringify(runtimeTrigger)});e.scrollIntoView({block:'center'});const r=e.getBoundingClientRect();return {x:r.x+r.width/2,y:r.y+r.height/2}})()`)
    await send('Input.dispatchMouseEvent',{type:'mouseMoved',...point})
  }
  await hoverWSRuntime()
  await until(()=>rowText(runtimePanel,'Awaiting first message'),'WS runtime details not shown')
  assert(wsRuntimeReads===1,'WS runtime must read exactly once on hover')
  await send('Input.dispatchMouseEvent',{type:'mouseMoved',x:2,y:2})
  await until(()=>evaluate(`!document.querySelector(${JSON.stringify(runtimePanel)})`),'WS hover panel did not close')
  await hoverWSRuntime()
  await until(()=>rowText(runtimePanel,'Awaiting first message'),'cached WS runtime not shown')
  assert(wsRuntimeReads===1,'quick reopen must reuse successful WS runtime')
  await send('Input.dispatchMouseEvent',{type:'mouseMoved',x:2,y:2})
  await until(()=>evaluate(`!document.querySelector(${JSON.stringify(runtimePanel)})`),'WS hover panel did not close again')
  await send('Emulation.setDeviceMetricsOverride',{width:390,height:850,deviceScaleFactor:1,mobile:false})
  await click(runtimeTrigger)
  await until(()=>rowText(runtimePanel,'Awaiting first message'),'narrow keyboard/click WS panel missing')
  await until(()=>evaluate(`(()=>{const r=document.querySelector(${JSON.stringify(runtimePanel)}).getBoundingClientRect();return r.left>=0&&r.right<=innerWidth+1&&r.top>=0&&r.bottom<=innerHeight+1})()`),'WS panel outside narrow viewport')
  assert(wsRuntimeReads===1,'narrow reopen must reuse WS runtime')
  wsRuntimeUnavailable=true
  await send('Input.dispatchMouseEvent',{type:'mouseMoved',x:2,y:2})
  await navigate('/admin/dashboard',runtimeTrigger)
  assert(wsRuntimeReads===1,'new dashboard mount requested WS runtime')
  await click(runtimeTrigger)
  await until(()=>rowText(runtimePanel,'Runtime status unavailable'),'WS runtime 503 unavailable not shown')
  assert(wsRuntimeReads===2,'unavailable WS runtime should not poll')
  wsRuntimeUnavailable=false
  await send('Emulation.setDeviceMetricsOverride',{width:1440,height:1100,deviceScaleFactor:1,mobile:false})
  console.log('PASS dashboard WS runtime browser: no initial request, hover, cached reopen, narrow click and unavailable state')
  // Homepage layout: the same built route, browser and fixture server, with
  // no live credentials or additional application request paths.
  dashboardLayoutEnabled=true
  const dashboardCache='[data-testid="group-cache-rate"]'
  const snapshots=()=>dashboardReads.filter(r=>r.path.endsWith('/dashboard/snapshot-v2'))
  await send('Input.dispatchMouseEvent',{type:'mouseMoved',x:2,y:2})
  await navigate('/admin/dashboard',dashboardCache+' li')
  await sleep(500)
  const pluginCatalogPath='/api/v1/plugins/entries'
  await until(()=>dashboardReads.some(r=>r.path===pluginCatalogPath),'initial plugin catalog request missing')
  const initialDashboardReads=dashboardReads.length
  const initialPluginRead=dashboardReads.filter(r=>r.path===pluginCatalogPath).at(-1)
  const pluginTimezone=await evaluate('Intl.DateTimeFormat().resolvedOptions().timeZone')
  const pluginQuery=JSON.stringify([['timezone',pluginTimezone]])
  assert(initialPluginRead.method==='GET'&&JSON.stringify(initialPluginRead.query)===pluginQuery,'initial plugin catalog query must preserve the shared timezone interceptor')
  assert(snapshots().length===1,'homepage initial load must use one snapshot')
  for(const theme of ['light','dark'])for(const width of [2560,1920,1440,1280,1024,768,390,320]){
    await send('Emulation.setDeviceMetricsOverride',{width,height:1100,deviceScaleFactor:1,mobile:false})
    await evaluate(`document.documentElement.classList.toggle('dark',${theme==='dark'})`)
    await sleep(350)
    const measured=await evaluate(`(()=>{
      const root=document.querySelector('.dashboard-layout'),cache=document.querySelector(${JSON.stringify(dashboardCache)}),trend=document.querySelector('[data-testid="admin-dashboard-token-bars"]'),secondary=document.querySelector('.dashboard-secondary'),model=document.querySelector('.dashboard-model'),anomaly=document.querySelector('[data-testid="pricing-anomalies"]');
      const rect=e=>{const r=e.getBoundingClientRect();return {x:r.x,y:r.y,right:r.right,bottom:r.bottom,width:r.width,height:r.height}};
      const rows=[...cache.querySelectorAll('li')];
      return {contentWidth:root.clientWidth,pageWidth:document.documentElement.scrollWidth,viewport:innerWidth,cacheWidth:cache.clientWidth-parseFloat(getComputedStyle(cache).paddingLeft)-parseFloat(getComputedStyle(cache).paddingRight),cache:rect(cache),trend:rect(trend),ranking:rect(secondary.firstElementChild),model:rect(model),anomaly:rect(anomaly),ring:rect(model.querySelector('.model-distribution-doughnut')),table:rect(model.querySelector('.model-distribution-content > div:nth-child(2)')),ids:rows.map(e=>Number(e.dataset.groupId)),rows:rows.map(rect),overflow:rows.some(e=>e.scrollWidth>e.clientWidth+1||e.querySelector('.group-cache-name').scrollWidth>e.querySelector('.group-cache-name').clientWidth+1),overlap:rows.some(e=>{const s=e.querySelector(':scope > div').children;return s[0].getBoundingClientRect().right>s[1].getBoundingClientRect().left+1}),bodyDirection:getComputedStyle(model.querySelector('.model-distribution-content')).flexDirection};
    })()`)
    const label='dashboard '+theme+' '+width
    dashboardEvidence.checks.push({label,...measured})
    assert(JSON.stringify(measured.ids)===JSON.stringify([1,2,3,4,5,6,7,8,9,10]),label+' must show exactly the top ten by requests')
    const fits=measured.pageWidth<=measured.viewport+1&&!measured.overflow&&!measured.overlap
    if(!fits){
      const shot=await send('Page.captureScreenshot',{format:'png'})
      await writeFile(join(dashboardEvidenceDir,theme+'-'+width+'-failure.png'),Buffer.from(shot.data,'base64'))
    }
    assert(fits,label+' page, long name or request/rate overflow '+JSON.stringify({pageWidth:measured.pageWidth,viewport:measured.viewport,overflow:measured.overflow,overlap:measured.overlap}))
    if(measured.contentWidth>=1120){
      assert(Math.abs(measured.cache.y-measured.trend.y)<2&&measured.cache.x>=measured.trend.right+20,label+' upper cards must be side by side')
      assert(measured.ranking.width>measured.model.width*1.8&&measured.model.x>=measured.ranking.right+20,label+' lower row must keep ranking wide')
    }else assert(measured.cache.bottom<=measured.trend.y+1&&measured.model.y>=measured.ranking.bottom,label+' single column must prioritize cache and keep model below ranking')
    if(measured.cacheWidth>=520){
      assert(measured.rows.slice(0,5).every(r=>Math.abs(r.x-measured.rows[0].x)<1)&&measured.rows.slice(5).every(r=>Math.abs(r.x-measured.rows[5].x)<1)&&measured.rows[5].x>measured.rows[0].right&&Math.abs(measured.rows[5].y-measured.rows[0].y)<2,label+' cache columns must be 1-5 then 6-10')
    }else assert(measured.rows.every(r=>Math.abs(r.x-measured.rows[0].x)<1)&&measured.rows[5].y>=measured.rows[4].bottom,label+' narrow cache must be one readable list')
    assert(measured.bodyDirection==='column'&&Math.abs(measured.ring.width-160)<1&&Math.abs(measured.ring.height-160)<1&&measured.table.y>=measured.ring.bottom,label+' model needs compact ring above full table')
    assert(measured.anomaly.y>=measured.model.bottom+20,label+' pricing anomaly must stay below model')
    if((theme==='light'&&[1920,1280].includes(width))||(theme==='dark'&&width===390)){
      const metrics=await send('Page.getLayoutMetrics')
      const shot=await send('Page.captureScreenshot',{format:'png',captureBeyondViewport:true,clip:{x:0,y:0,width,height:Math.ceil(metrics.cssContentSize.height),scale:1}})
      await writeFile(join(dashboardEvidenceDir,theme+'-'+width+'.png'),Buffer.from(shot.data,'base64'))
    }
  }
  const resizeEndedAt=Date.now()
  const resizeReads=dashboardReads.slice(initialDashboardReads)
  // PluginHost already subscribes to a catalog refresh every 5s. Check that
  // existing cadence separately; every other API must stay unchanged.
  const pollTimes=[initialPluginRead.at,...resizeReads.map(r=>r.at)]
  const elapsed=resizeEndedAt-initialPluginRead.at
  const minPolls=Math.max(0,Math.floor((elapsed-1000)/5000)),maxPolls=Math.floor((elapsed+1000)/5000)
  dashboardEvidence.resizeNetwork={initialReadCount:initialDashboardReads,initialPluginAt:initialPluginRead.at,resizeEndedAt,elapsed,minPolls,maxPolls,pluginTimezone,reads:resizeReads}
  assert(resizeReads.every(r=>r.path===pluginCatalogPath),'CSS resizing/theme added non-catalog requests: '+JSON.stringify(resizeReads))
  assert(resizeReads.length>=minPolls&&resizeReads.length<=maxPolls&&resizeReads.every(r=>r.method==='GET'&&JSON.stringify(r.query)===pluginQuery)&&pollTimes.slice(1).every((at,i)=>at-pollTimes[i]>=4000&&at-pollTimes[i]<=6000)&&resizeEndedAt-pollTimes.at(-1)<=6000,'plugin catalog polling count or 5s cadence changed: '+JSON.stringify(resizeReads))
  assert(!dashboardReads.some(r=>r.path.endsWith('/dashboard/user-breakdown')),'model breakdown must remain lazy')
  await send('Emulation.setDeviceMetricsOverride',{width:1440,height:1100,deviceScaleFactor:1,mobile:false})
  await evaluate("document.documentElement.classList.remove('dark')")
  // Date/recent modes still use the original accepted snapshot and labels.
  async function dashboardButton(text){
    const lookup=`[...document.querySelectorAll('button')].find(e=>e.textContent.trim().toLowerCase()===${JSON.stringify(text.toLowerCase())})`
    await until(()=>evaluate(`!!(${lookup})&&!(${lookup}).disabled`),'dashboard button unavailable: '+text)
    await evaluate(`(${lookup}).click()`)
  }
  let previousGroupTag=dashboardRangeTag(snapshots().at(-1).params)
  assert(await rowText(dashboardCache+' li[data-group-id="1"]',previousGroupTag),'initial groups must use the initial snapshot')
  for(const text of ['Last 3 hours','Yesterday','Last 7 days']){
    const expectedDates=await evaluate(`(()=>{const now=new Date(),start=new Date(now),end=new Date(now),fmt=d=>[d.getFullYear(),String(d.getMonth()+1).padStart(2,'0'),String(d.getDate()).padStart(2,'0')].join('-');if(${JSON.stringify(text)}==='Yesterday'){start.setDate(start.getDate()-1);end.setDate(end.getDate()-1)}else start.setDate(start.getDate()-6);return {start:fmt(start),end:fmt(end)}})()`)
    const before=snapshots().length
    await dashboardButton(text)
    await until(()=>snapshots().length===before+1,'range change must fetch one snapshot')
    const query=snapshots().at(-1).params
    assert(text==='Last 3 hours'?Date.parse(query.end_time)-Date.parse(query.start_time)===180*60000:query.start_date===expectedDates.start&&query.end_date===expectedDates.end,'range query must use exact selected bounds')
    const currentGroupTag=dashboardRangeTag(query)
    await until(()=>rowText(dashboardCache+' li[data-group-id="1"]',currentGroupTag),'new range must render new snapshot groups')
    assert(!(await rowText(dashboardCache,previousGroupTag)),'new range retained previous snapshot groups')
    assert(await evaluate(`document.querySelectorAll(${JSON.stringify(dashboardCache+' li')}).length===10`),'new snapshot lost groups')
    const exactWindow=text==='Last 3 hours'?await evaluate(`${JSON.stringify([query.start_time,query.end_time])}.map(x=>new Intl.DateTimeFormat(undefined,{month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',hourCycle:'h23'}).format(new Date(x))).join(' – ')`):query.start_date+' – '+query.end_date
    assert(await rowText(dashboardCache,(text==='Last 3 hours'?'Statistics window: ':'Statistics dates: ')+exactWindow+' (local time)'),'group data must have the exact accepted snapshot window')
    await sleep(150)
    assert(snapshots().length===before+1,'range change issued an extra snapshot')
    previousGroupTag=currentGroupTag
  }
  await click('.dashboard-model tbody tr')
  await until(()=>rowText('.dashboard-model','layout-user@example.invalid'),'model user drilldown stopped working')
  assert(dashboardReads.filter(r=>r.path.endsWith('/dashboard/user-breakdown')).length===1,'model drilldown must remain exactly one request on click')
  await click('[data-testid="pricing-anomaly-toggle"]')
  await until(()=>rowText('[data-testid="pricing-anomaly-details"]','fixture-missing-price'),'pricing anomaly expansion lost original details')
  const beforeFailure=snapshots().length
  dashboardSnapshotFailure=true
  await dashboardButton('Refresh')
  await until(()=>snapshots().length===beforeFailure+1,'manual refresh must use one snapshot')
  await until(()=>rowText('[data-testid="admin-dashboard-token-bars"]','Could not load token usage'),'snapshot failure response was not applied')
  await until(()=>evaluate("[...document.querySelectorAll('button')].some(e=>e.textContent.trim()==='Refresh'&&!e.disabled)"),'refresh did not settle after failure')
  assert(await rowText(dashboardCache,'No data available')&&!(await rowText(dashboardCache,previousGroupTag))&&await evaluate(`!document.querySelector(${JSON.stringify(dashboardCache+' li')})`),'settled failure must clear stale groups and show empty state')
  dashboardSnapshotFailure=false
  dashboardGroupCount=0
  await dashboardButton('Refresh')
  await until(()=>rowText(dashboardCache,'No data'),'empty cache state missing after recovery')
  assert(await evaluate(`document.querySelectorAll(${JSON.stringify(dashboardCache+' li')}).length===0`),'empty result must not create placeholders')
  dashboardGroupCount=6
  await dashboardButton('Refresh')
  await until(()=>evaluate(`document.querySelectorAll(${JSON.stringify(dashboardCache+' li')}).length===6`),'six-group result must recover without placeholders')
  dashboardEvidence.requests=dashboardReads
  dashboardEvidence.passed=true
  dashboardLayoutEnabled=false
  console.log('PASS dashboard cache layout: top ten, column order, 16 viewport/themes, long names, unchanged resize requests, ranges, model drilldown, anomalies, failure and recovery')
  const initialPageQuoteReads=quoteReads
  const initialDetailQuoteReads=detailQuoteReads
  await navigate('/admin/accounts','[data-testid="account-edit"]')
  assert(quoteReads===initialPageQuoteReads&&detailQuoteReads===initialDetailQuoteReads,'account first screen must not fetch video quotes')
  await click('[data-testid="account-edit"]')
  await until(()=>evaluate('!!document.querySelector(\'[data-testid="video-settings-specification"]\')'),'video account editor did not render')
  await until(()=>quoteReads===initialPageQuoteReads+1&&detailQuoteReads===initialDetailQuoteReads+1,'edit must load one lazy classification snapshot and one detail quote')
  const noAssociatedPrices=()=>evaluate(`(()=>{const root=document.querySelector('[data-testid="video-settings-specification"]');return !!root&&!root.textContent.includes('Associated selling prices')&&!root.textContent.includes('关联分组售价')})()`)
  assert(await noAssociatedPrices(),'account specification shows associated selling prices')
  await matrix('account specification','[data-testid="video-settings-specification"]')
  const endpoint=name=>`[data-testid="openai-endpoint-capability-${name}"]`
  assert(await evaluate(`!document.querySelector(${JSON.stringify(endpoint('chat_completions'))}).checked&&!document.querySelector(${JSON.stringify(endpoint('images'))}).checked&&!document.querySelector(${JSON.stringify(endpoint('chat_completions'))}).disabled`),'legacy ineffective capabilities must not be selected automatically')
  await pointerClick(endpoint('chat_completions'))
  await pointerClick(endpoint('images'))

  assert(await evaluate('document.querySelector(\'[data-testid="openai-video-default-seconds"]\').value')==='5','account original value')
  await setInput('[data-testid="openai-video-default-seconds"]','10')
  await click('button[form="edit-account-form"][type="submit"]')
  await until(()=>evaluate(`(()=>{const b=[...document.querySelectorAll('button')].find(b=>b.getClientRects().length&&['Confirm save','确认保存'].includes(b.textContent.trim()));if(!b)return false;b.click();return true})()`),'video impact confirmation did not appear')
  await until(()=>changes.some(x=>x.kind==='account'),'account save did not reach fixture')
  assert(changes.find(x=>x.kind==='account').input.credentials.openai_videos.default_seconds===10,'account saved duration')
  assert(JSON.stringify(changes.find(x=>x.kind==='account').input.credentials.openai_capabilities)===JSON.stringify(['chat_completions','images','videos','media_multi_endpoint']),'explicit mixed capabilities saved')

  assert(changes.find(x=>x.kind==='account').input.load_factor===0&&!Object.hasOwn(account,'load_factor'),'fixture readback honors the original clear load factor contract')
  assert(changes.find(x=>x.kind==='account').input.credentials.openai_videos.model_overrides['provider-video'].cost_rules[0].price===0.6,'account cost override preserved')
  await until(()=>evaluate('!!document.querySelector(\'[data-testid="video-price-warnings"]\')'),'account parent warning missing')
  await until(()=>evaluate('!document.querySelector("#edit-account-form")?.getClientRects().length'),'original account editor did not finish closing')
  await pointerClick('[data-testid="account-edit"]')
  await until(()=>evaluate('document.querySelector(\'[data-testid="openai-video-default-seconds"]\')?.value==="10"'),'account reopen not updated')
  const bulkTools='[data-testid="video-relay-bulk-tools"]'
  const bulkTest=name=>'[data-testid="'+name+'"]'
  async function selectBulkModels(){
    await until(()=>evaluate(`(()=>{const names=[...document.querySelectorAll('[data-testid="video-relay-select-model"]')].map(x=>x.value).sort();return JSON.stringify(names)===JSON.stringify(['provider-video','provider-video-alt'])})()`),'expected two exact saved model rows')
    assert(await noAssociatedPrices(),'model override rows show associated selling prices')
    await pointerClick(bulkTest('video-relay-select-all'))
    await until(()=>evaluate(`document.querySelectorAll('[data-testid="video-relay-select-model"]:checked').length===2&&!document.querySelector('[data-testid="video-relay-open-bulk"]')?.disabled`),'two model rows not selected')
  }

  async function checkBulkLayout(selector){
    for(const width of [1440,320,256]){
      await send('Emulation.setDeviceMetricsOverride',{width,height:880,deviceScaleFactor:1,mobile:false})
      await sleep(350)
      const status=await evaluate(`(()=>{const root=document.querySelector(${JSON.stringify(selector)});if(!root)return false; const r=root.getBoundingClientRect();return document.documentElement.scrollWidth<=innerWidth+2&&r.width>0&&[...root.querySelectorAll("input,select,textarea,button")].filter(e=>e.getClientRects().length).every(e=>{const b=e.getBoundingClientRect();return b.width>0&&b.left>=r.left-2&&b.right<=r.right+2})})()`)
      assert(status,'bulk video layout at '+width+' '+selector)
    }
    await send('Emulation.setDeviceMetricsOverride',{width:1440,height:1100,deviceScaleFactor:1,mobile:false})
  }
  assert(pricingPreviews.length===0,'opening accounts must not fetch costs')
  await selectBulkModels()
  await pointerClick(bulkTest('video-relay-open-bulk'))
  await pointerClick(bulkTest('video-relay-bulk-mode-paste'))
  await setInput(bulkTest('video-relay-bulk-paste'),JSON.stringify([{model:'provider-video',min_seconds:4},{model:'provider-video-alt',resolutions:['4k']}]))
  await pointerClick(bulkTest('video-relay-bulk-preview'))
  await until(()=>rowText(bulkTest('video-relay-bulk-result'),'normalized to 5'),'effective discrete boundary missing')
  await checkBulkLayout(bulkTest('video-relay-bulk-editor'))
  await pointerClick(bulkTest('video-relay-bulk-cancel'))
  await until(()=>evaluate('!document.querySelector('+JSON.stringify(bulkTest('video-relay-bulk-editor'))+')'),'bulk cancellation did not close editor')
  assert(pricingPreviews.length===0&&changes.filter(x=>x.kind==='account').length===1,'cancelled batch must not save or fetch')
  await pointerClick(bulkTest('video-relay-open-bulk'))
  await pointerClick(bulkTest('video-relay-bulk-mode-paste'))
  await setInput(bulkTest('video-relay-bulk-paste'),JSON.stringify([{model:'provider-video',min_seconds:4},{model:'provider-video-alt',min_seconds:4}]))
  await pointerClick(bulkTest('video-relay-bulk-preview'))
  await pointerClick(bulkTest('video-relay-bulk-apply'))
  await pointerClick(bulkTest('video-relay-open-cost'))
  await setInput(bulkTest('video-relay-cost-factor'),'2')
  await pointerClick(bulkTest('video-relay-cost-preview'))
  await until(()=>rowText(bulkTest('video-relay-cost-result'),'Proposed full cost rules'),'cost proposal missing')
  assert(pricingPreviews.length===1,'cost preview must be explicit and single')
  await checkBulkLayout(bulkTest('video-relay-cost-import'))
  await pointerClick(bulkTest('video-relay-cost-candidate'))
  await pointerClick(bulkTest('video-relay-cost-apply'))
  await until(()=>evaluate('!document.querySelector('+JSON.stringify(bulkTest('video-relay-cost-import'))+')'),'cost application did not close preview')
  assert(changes.filter(x=>x.kind==='account').length===1,'apply is only local')
  const bulkFormValidity=await evaluate(`(()=>{const form=document.querySelector('#edit-account-form');if(!form)return {missing:true};const invalid=[...form.elements].filter(e=>e.willValidate&&!e.validity.valid).map(e=>({type:e.type,testId:e.dataset.testid,ariaLabel:e.getAttribute('aria-label'),label:e.closest('label')?.textContent.trim().slice(0,120),message:e.validationMessage}));return {valid:form.checkValidity(),invalid}})()`)
  assert(bulkFormValidity.valid,'bulk account form failed native validation: '+JSON.stringify(bulkFormValidity))
  // Use the same visible, enabled submit button as an administrator; never bypass validation.
  await pointerClick('button[form="edit-account-form"][type="submit"]')
  await until(()=>evaluate(`(()=>{const b=[...document.querySelectorAll('button')].find(b=>b.getClientRects().length&&['Confirm save','确认保存'].includes(b.textContent.trim()));if(!b)return false;b.click();return true})()`),'video impact confirmation did not appear')
  await until(()=>changes.filter(x=>x.kind==='account').length===2,'bulk save did not reach original account endpoint').catch(async error=>{
    const diagnostic=await evaluate(`(()=>{const form=document.querySelector('#edit-account-form'),button=document.querySelector('button[form="edit-account-form"][type="submit"]');return {formPresent:!!form,valid:form?.checkValidity(),submitDisabled:button?.disabled,submitText:button?.textContent.trim(),visibleAlerts:[...document.querySelectorAll('[role="alert"]')].filter(e=>e.getClientRects().length).length}})()`)
    throw new Error(error.message+' '+JSON.stringify(diagnostic))
  })
  const bulkSaved=changes.filter(x=>x.kind==='account').at(-1).input.credentials
  assert(bulkSaved.model_mapping['video-public']==='provider-video'&&bulkSaved.model_mapping['video-public-alt']==='provider-video-alt'&&bulkSaved.model_mapping['public-image']==='provider-image'&&bulkSaved.model_mapping['public-chat']==='provider-chat','video and ordinary model mappings unchanged')
  assert(bulkSaved.openai_videos.model_overrides['provider-video'].min_seconds===4&&bulkSaved.openai_videos.model_overrides['provider-video'].cost_rules[0].price===0.6,'bulk original costs retained')
  assert(bulkSaved.openai_videos.model_overrides['provider-video'].models_by_seconds['10']==='provider-video-10'&&bulkSaved.openai_videos.model_overrides['provider-video'].timing_note==='Fixture sample','bulk old switch and timing retained')
  assert(bulkSaved.openai_videos.model_overrides['provider-video-alt'].cost_rules[0].price===1.6,'selected cost on original save')
  await until(()=>evaluate('!!document.querySelector(\'[data-testid="video-price-warnings"]\')'),'original warning after bulk save missing')
  await until(()=>evaluate('!document.querySelector("#edit-account-form")?.getClientRects().length'),'bulk account editor did not finish closing')
  await pointerClick('[data-testid="account-edit"]')
  await until(()=>rowText(bulkTools,'Apply specifications in bulk'),'bulk form reopen')
  await selectBulkModels()
  await pointerClick(bulkTest('video-relay-open-bulk'))
  await pointerClick(bulkTest('video-relay-bulk-preview'))
  await until(()=>evaluate(`(()=>{const row=[...document.querySelectorAll('[data-testid="video-relay-bulk-result-row"]')].find(r=>r.querySelector('p')?.textContent.trim()==='provider-video');const field=row?.querySelector('[data-testid="video-relay-bulk-diff-min_seconds"]');return field?.querySelector('[data-testid="video-relay-bulk-value-before"]')?.textContent.trim()==='5'&&field?.querySelector('[data-testid="video-relay-bulk-value-after"]')?.textContent.trim()==='5'})()`),'model-specific canonical min=5 on fixture readback')
  await pointerClick(bulkTest('video-relay-bulk-cancel'))
  console.log('PASS video bulk and cost: original form selection, paste preview/cancel/apply, one cost request, cost-only application, original save and fixture readback; 1440/320/256 layouts')


  // B9: actual full-account controls, saved format and independent inherited
  // blocks. No new HTTP route; submit via the original account form.
  const refSelector='[data-testid="video-reference-limits"]'
  await until(()=>evaluate('document.querySelectorAll('+JSON.stringify(refSelector)+').length>=2'),'reference settings missing')
  const protocolSelector='[data-testid="video-status-identity"]'
  await until(()=>evaluate(`document.querySelector(${JSON.stringify(protocolSelector)})?.value==="strict"`),'default strict status protocol missing')
  await setInput(protocolSelector,'path_bound')
  await setInput('[data-testid="video-reference-format"]','frame_and_references')
  const defaultRef=refSelector
  await click(defaultRef+' [data-testid="video-reference-custom"]')
  await checkBulkLayout(defaultRef)
  // The first model override follows the default block in the existing form.
  await evaluate(`(()=>{const el=document.querySelectorAll('[data-testid="video-reference-limits"]')[1]?.querySelector('[data-testid="video-reference-custom"]');if(!el)throw new Error('missing override');el.click()})()`)
  await evaluate(`(()=>{const root=document.querySelectorAll('[data-testid="video-reference-limits"]')[1];const count=root.querySelector('[data-testid="video-reference-max_images"]');count.value='0';count.dispatchEvent(new Event('input',{bubbles:true}));root.querySelector('[data-testid="video-reference-allow_first_frame"]').click()})()`)
  // Keep the first model's frame-only override and set the second model to a
  // single source through the very same per-model controls and save.
  const singleFormat='[data-testid="video-model-reference-format"]'
  await until(()=>evaluate(`document.querySelectorAll(${JSON.stringify(singleFormat)}).length===2`),'model reference format controls missing')
  assert(await evaluate(`JSON.stringify([...document.querySelector('[data-testid="video-reference-format"]').options].map(o=>o.value))===JSON.stringify(['arrays','frame_and_references'])`),'root is unchanged: two legacy formats only')
  await evaluate(`(()=>{const el=document.querySelectorAll(${JSON.stringify(singleFormat)})[1];el.value='single_video_url';el.dispatchEvent(new Event('change',{bubbles:true}));document.querySelectorAll('[data-testid="video-reference-limits"]')[2].querySelector('[data-testid="video-reference-custom"]').click()})()`)
  await until(()=>evaluate(`!!document.querySelectorAll('[data-testid="video-reference-limits"]')[2]?.querySelector('[data-testid="video-reference-max_videos"]')`),'single source explicit limits missing')
  await evaluate(`(()=>{const root=document.querySelectorAll('[data-testid="video-reference-limits"]')[2];for(const [name,value] of [['max_images','0'],['max_videos','1']]){const count=root.querySelector('[data-testid="video-reference-'+name+'"]');count.value=value;count.dispatchEvent(new Event('input',{bubbles:true}))}root.querySelector('[data-testid="video-reference-require_image_or_video"]').click()})()`)
  await pointerClick('button[form="edit-account-form"][type="submit"]')
  await until(()=>evaluate(`(()=>{const b=[...document.querySelectorAll('button')].find(b=>b.getClientRects().length&&['Confirm save','确认保存'].includes(b.textContent.trim()));if(!b)return false;b.click();return true})()`),'video impact confirmation did not appear')
  await until(()=>changes.filter(x=>x.kind==='account').length===3,'reference settings save missing')
  const refSaved=changes.filter(x=>x.kind==='account').at(-1).input.credentials.openai_videos
  assert(refSaved.status_identity==='path_bound'&&!Object.values(refSaved.model_overrides).some(row=>Object.hasOwn(row,'status_identity')),'account root query identifier protocol saved')
  assert(refSaved.reference_format==='frame_and_references'&&refSaved.reference_limits.max_images===1,'default format and limits saved')
  assert(Object.values(refSaved.model_overrides).some(row=>row.reference_limits?.max_images===0&&row.reference_limits?.allow_first_frame),'independent first-frame override saved')
  const sourceSaved=refSaved.model_overrides['provider-video-alt']
  const sourceLimits={max_images:0,max_videos:1,max_audios:0,max_total:1,allow_first_frame:false,allow_last_frame:false,allow_image_base64:false,image_base64_max_bytes:0,base64_total_max_bytes:0,allow_audio_only:false,require_image_or_video:true,reference_resolutions:['1440p']}
  assert(sourceSaved.reference_format==='single_video_url'&&Object.keys(sourceSaved.reference_limits).length===Object.keys(sourceLimits).length&&Object.entries(sourceLimits).every(([key,value])=>JSON.stringify(sourceSaved.reference_limits[key])===JSON.stringify(value)),'single source format and exact explicit limits saved')
  assert(!Object.hasOwn(refSaved.model_overrides['provider-video'],'reference_format')&&refSaved.model_overrides['provider-video'].reference_limits.allow_first_frame,'other model still inherits root frame format')
  assert(sourceSaved.cost_rules[0].price===1.6&&refSaved.model_overrides['provider-video'].cost_rules[0].price===0.6,'format edit did not change existing costs')
  await until(()=>evaluate('!document.querySelector("#edit-account-form")?.getClientRects().length'),'reference settings editor did not close')
  await pointerClick('[data-testid="account-edit"]')
  await until(()=>evaluate('document.querySelector("[data-testid=video-reference-format]")?.value==="frame_and_references"'),'reference format not read back')
  assert(await evaluate(`document.querySelector(${JSON.stringify(protocolSelector)})?.value==="path_bound"`),'query identifier protocol not read back')
  assert(await evaluate('!![...document.querySelectorAll("[data-testid=video-reference-allow_first_frame]")].find(x=>x.checked)'),'frame override not read back')
  assert(await evaluate(`(()=>{const formats=[...document.querySelectorAll(${JSON.stringify(singleFormat)})].map(e=>e.value),limits=document.querySelectorAll('[data-testid="video-reference-limits"]')[2];return JSON.stringify(formats)===JSON.stringify(['','single_video_url'])&&limits.querySelector('[data-testid="video-reference-max_videos"]').value==='1'&&limits.querySelector('[data-testid="video-reference-require_image_or_video"]').checked})()`),'single source and other inherited format not read back')
  await checkBulkLayout(defaultRef)
  console.log('PASS video references: account format, inherited, frame-only and single-source material blocks, original save/readback, 1440/320/256 layouts')
  console.log('PASS B10 account query identifier protocol: default strict, root selection, original form save and readback')
  // Mixed edit readback and original selected-account bulk entry: no new
  // account split, no video toggle or credentials override in append payload.
  assert(await evaluate(`document.querySelector(${JSON.stringify(endpoint('chat_completions'))}).checked&&document.querySelector(${JSON.stringify(endpoint('images'))}).checked&&document.querySelector(${JSON.stringify(endpoint('videos'))}).checked`),'mixed account readback')
  await navigate('/admin/accounts','[data-testid="account-edit"]')
  await pointerClick('[data-row-id="21"] input[type="checkbox"]')
  await pointerClick('[data-testid="account-bulk-edit-selected"]')
  await pointerClick('#bulk-edit-openai-endpoint-capabilities-label')
  await until(()=>evaluate(`document.querySelector('#bulk-edit-openai-endpoint-capabilities-enabled')?.checked===true&&document.querySelector('[data-testid="bulk-edit-openai-append-capabilities"]')?.disabled===false`),'bulk capability switch did not enable')
  await pointerClick('[data-testid="bulk-edit-openai-append-capabilities"]')
  await until(()=>evaluate(`document.querySelector('[data-testid="bulk-edit-openai-append-capabilities"]')?.checked===true&&!!document.querySelector('[data-testid="bulk-edit-openai-endpoint-capability-audio_speech"]')`),'bulk append did not enable')
  const addEmbedding='[data-testid="bulk-edit-openai-endpoint-capability-embeddings"]'
  assert(await evaluate(`!document.querySelector(${JSON.stringify(addEmbedding)}).checked&&!document.querySelector('[data-testid="bulk-edit-openai-endpoint-capability-videos"]')`),'append starts with no requested additions and cannot toggle videos')
  await pointerClick(addEmbedding)
  await until(()=>evaluate(`document.querySelector(${JSON.stringify(addEmbedding)})?.checked===true`),'embedding addition not selected')
  const addSpeech='[data-testid="bulk-edit-openai-endpoint-capability-audio_speech"]'
  assert(await evaluate(`document.querySelector(${JSON.stringify(addSpeech)})?.checked===false`),'speech is never selected implicitly')
  await pointerClick(addSpeech)
  await until(()=>evaluate(`document.querySelector(${JSON.stringify(addSpeech)})?.checked===true`),'speech addition not selected')
  await pointerClick('button[form="bulk-edit-account-form"][type="submit"]')
  await until(()=>changes.some(x=>x.kind==='bulkCapabilities'),'capability append did not reach original bulk endpoint')
  assert(JSON.stringify(changes.find(x=>x.kind==='bulkCapabilities').input.add_openai_capabilities)===JSON.stringify(['embeddings','audio_speech']),'append selected endpoints only')
  await until(()=>evaluate('!document.querySelector("#bulk-edit-account-form")'),'bulk edit should close on success')
  await pointerClick('[data-testid="account-edit"]')
  await until(()=>evaluate(`document.querySelector(${JSON.stringify(endpoint('embeddings'))})?.checked&&document.querySelector(${JSON.stringify(endpoint('audio_speech'))})?.checked`),'appended embeddings and speech did not reopen')

  // Standard creation uses the real dialog, one existing quote request and
  // the existing account create endpoint, not a second model-list control.
  await navigate('/admin/accounts','[data-testid="account-create"]')
  const initialQuoteReads=quoteReads
  async function openCreateFixture(name, key) {
    await pointerClick('[data-testid="account-create"]')
    await until(()=>evaluate('!!document.querySelector("#create-account-form")'),'create account form unavailable')
    await evaluate(`(()=>{const button=[...document.querySelectorAll('#create-account-form [data-tour="account-form-platform"] button')].find(b=>b.textContent.trim()==='OpenAI');if(!button)throw new Error('OpenAI platform unavailable');button.click()})()`)
    await until(()=>evaluate(`!!document.querySelector('#create-account-form [data-tour="account-form-type"]')`),'OpenAI account type selector missing')
    await evaluate(`(()=>{const button=[...document.querySelectorAll('#create-account-form [data-tour="account-form-type"] button')].find(b=>b.querySelector('span')?.textContent.trim()==='API Key');if(!button)throw new Error('API Key type unavailable');button.click()})()`)
    await setInput('#create-account-form input[type="text"]',name)
    await setInput('#create-account-form input[type="password"]',key)
  }
  await openCreateFixture('Mixed create fixture','fixture-mixed-key')
  // Clear the ordinary whitelist using its existing affordance; no new model classification is needed.
  await evaluate(`(()=>{const button=[...document.querySelectorAll('#create-account-form button')].find(b=>b.textContent.trim()==='Clear all models');if(!button)throw new Error('existing clear models action unavailable');button.click()})()`)
  await pointerClick(endpoint('videos'))
  await pointerClick(endpoint('images'))
  await pointerClick(endpoint('audio_speech'))
  await pointerClick('[data-tour="account-form-groups"] input[type="checkbox"]')
  await until(()=>evaluate(`!!document.querySelector('[data-testid="video-relay-select-model"][value="video-public"]')`),'creation quote did not derive public video base from associated price')
  assert(await evaluate(`!document.querySelector('[data-testid="video-relay-select-model"][value="public-image"]')&&!document.querySelector('[data-testid="video-relay-select-model"][value="public-speech"]')`),'ordinary per-request speech/image cards appeared as video rows')
  assert(await noAssociatedPrices(),'classified create form shows associated selling prices')
  await checkBulkLayout('[data-testid="video-settings-specification"]')
  await pointerClick('button[form="create-account-form"][type="submit"]')
  await until(()=>changes.some(x=>x.kind==='createdAccount'),'create save did not reach original endpoint')
  assert(JSON.stringify(changes.find(x=>x.kind==='createdAccount').input.credentials.openai_capabilities)===JSON.stringify(['chat_completions','embeddings','audio_speech','images','videos','media_multi_endpoint']),'create mixed capability payload')
  assert(quoteReads===initialQuoteReads+1,'creation must reuse the single lazy quote request')
  await until(()=>evaluate('!document.querySelector("#create-account-form")'),'mixed create form did not close')
  await openCreateFixture('Ordinary speech fixture','fixture-ordinary-speech-key')
  assert(await evaluate(`!document.querySelector(${JSON.stringify(endpoint('audio_speech'))}).checked&&document.querySelector(${JSON.stringify(endpoint('chat_completions'))}).checked&&document.querySelector(${JSON.stringify(endpoint('embeddings'))}).checked`),'ordinary defaults changed before speech opt-in')
  await pointerClick(endpoint('audio_speech'))
  await evaluate(`(()=>{const button=[...document.querySelectorAll('#create-account-form button')].find(b=>b.textContent.trim()==='Clear all models');if(!button)throw new Error('existing clear models action unavailable');button.click()})()`)
  await pointerClick('[data-tour="account-form-groups"] input[type="checkbox"]')
  assert(await evaluate(`!document.querySelector('[data-testid="video-settings-specification"]')`),'ordinary speech must not create video settings')
  await pointerClick('button[form="create-account-form"][type="submit"]')
  await until(()=>changes.filter(x=>x.kind==='createdAccount').length===2,'ordinary speech save did not reach original create endpoint')
  const ordinarySpeechCredentials=changes.filter(x=>x.kind==='createdAccount').at(-1).input.credentials
  assert(JSON.stringify(ordinarySpeechCredentials.openai_capabilities)===JSON.stringify(['chat_completions','embeddings','audio_speech'])&&!Object.hasOwn(ordinarySpeechCredentials,'openai_videos'),'speech opt-in lost default ordinary capabilities or created a video root')
  assert(quoteReads===initialQuoteReads+1,'ordinary speech must not fetch a second quote snapshot')
  console.log('PASS speech administration: explicit opt-in, mixed and ordinary creation, existing bulk append/readback, shared concurrency settings and original non-video pricing rows')
  console.log('PASS mixed capabilities: old ineffective entries not activated, explicit edit/reopen, selected target append, original create, video-only model classification without associated selling-price DOM and 1440/320/256 layouts')
  await navigate('/admin/groups','[data-testid="group-edit"]')
  await click('[data-testid="group-edit"]')
  await until(()=>evaluate('!!document.querySelector(\'[data-testid="pricing-entry-toggle"]\')'),'group pricing editor missing')
  await click('[data-testid="pricing-entry-toggle"]')
  await until(()=>evaluate('!!document.querySelector(\'[data-testid="video-price-rules"]\')'),'group rules missing')
  await matrix('group rules','[data-testid="video-price-rules"]')
  await setInput('[data-testid="video-price-rules"] input[step="any"]','0.9')
  await click('[data-testid="add-video-rule"]')
  await evaluate(`(()=>{const root=document.querySelector('[data-testid="video-price-rules"]');const prices=root.querySelectorAll('input[step="any"]');const price=prices[prices.length-1];price.value='1.2';price.dispatchEvent(new Event('input',{bubbles:true}));const conditions=root.querySelectorAll('input[type="checkbox"]');conditions[conditions.length-1].click()})()`)

  await click('button[form="edit-group-form"][type="submit"]')
  await until(()=>changes.some(x=>x.kind==='group'),'group save did not reach fixture')
  const savedGroup=changes.find(x=>x.kind==='group').input.model_pricing[0]
  assert(savedGroup.video_rules[0].price===0.9&&savedGroup.per_request_price===null&&savedGroup.intervals.length===0,'group rule save preserved exclusive mode')
  assert(savedGroup.video_rules.some(r=>r.has_reference_video===true&&r.price===1.2),'independent reference-video price saved')
  await until(()=>evaluate('!!document.querySelector(\'[data-testid="video-price-warnings"]\')'),'group parent warning missing')
  await click('[data-testid="group-edit"]')
  await until(()=>evaluate('!!document.querySelector(\'[data-testid="pricing-entry-toggle"]\')'),'group reopen missing')
  await click('[data-testid="pricing-entry-toggle"]')
  assert(await evaluate('document.querySelector(\'[data-testid="video-price-rules"] input[step="any"]\')?.value')==='0.9','group reopen price')
  await navigate('/admin/video-tasks','[data-testid="video-task-data"] [data-row-id]')
  await until(()=>evaluate('document.body.textContent.includes("¥-0.10000000")&&document.body.textContent.includes("¥0.00000000")'),'task cost / profit missing')
  assert(positiveChecks===0&&zeroChecks===0,'page load must not check upstream')
  diagnosticActive=true
  const diagnosticOpen='[data-row-id="'+tasks[2].task_id+'"] [data-testid="video-diagnostic-open"]'
  const diagnosticDir=join(dashboardEvidenceDir,'video-upstream-diagnostic')
  await mkdir(diagnosticDir,{recursive:true})
  const closeDiagnostic=async()=>{await click('.modal-overlay .modal-header button');await until(()=>evaluate('!document.querySelector("[data-testid=video-diagnostic-body]")'),'diagnostic did not clear')}
  for(const width of [1280,390]){
    await send('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:width<500})
    const before=diagnosticRequests.length
    await click(diagnosticOpen)
    await until(()=>rowText('[data-testid="video-diagnostic-body"]','ordinary parameter explanation'),'diagnostic body absent')
    assert(diagnosticRequests.length===before+1,'opening details must issue exactly one GET')
    assert(await evaluate('!window.diagnosticExecuted&&!document.querySelector("[data-testid=video-diagnostic-body] img")'),'diagnostic HTML was executed')
    assert(await evaluate('(()=>{const e=document.querySelector(".modal-content"),r=e.getBoundingClientRect();return r.left>=-1&&r.right<=innerWidth+1&&document.documentElement.scrollWidth<=innerWidth+1})()'),'diagnostic modal overflows '+width)
    const shot=await send('Page.captureScreenshot',{format:'png'})
    await writeFile(join(diagnosticDir,width+'.png'),Buffer.from(shot.data,'base64'))
    await closeDiagnostic()
  }
  for(const [mode,message] of [['failure','Could not load'],['401','Your current login'],['missing','no longer exists'],['corrupt','cannot be read'],['empty','No upstream error']]){
    diagnosticMode=mode
    await click(diagnosticOpen)
    await until(()=>rowText('[data-testid="video-diagnostic-dialog"]',message),'missing diagnostic '+mode+' state')
    if(mode==='failure'){
      diagnosticMode='ok';await click('[data-testid="video-diagnostic-retry"]')
      await until(()=>rowText('[data-testid="video-diagnostic-body"]','ordinary parameter explanation'),'diagnostic retry failed')
    }
    await closeDiagnostic()
  }
  diagnosticMode='delay'
  await click(diagnosticOpen)
  await until(()=>rowText('[data-testid="video-diagnostic-dialog"]','Loading'),'missing diagnostic loading state')
  await closeDiagnostic();await sleep(850)
  assert(!(await evaluate('!!document.querySelector("[data-testid=video-diagnostic-body]")')),'late diagnostic reopened after closing')
  assert(!diagnosticRequests.some(r=>r.path.includes('/auth/refresh')||r.path.includes('/check-upstream-charge')||r.method==='POST'),'details triggered refresh, billing or submission')
  await writeFile(join(diagnosticDir,'requests.json'),JSON.stringify(diagnosticRequests,null,2))
  diagnosticMode='ok';diagnosticActive=false
  await send('Emulation.setDeviceMetricsOverride',{width:1180,height:1100,deviceScaleFactor:1,mobile:false})
  console.log('PASS video upstream diagnostic: explicit single GET, pure text, desktop/mobile, errors, retry, no automatic refresh, discard on close')

  const positiveRow='[data-row-id="'+chargePositiveID+'"]'
  const zeroRow='[data-row-id="'+chargeZeroID+'"]'
  const checkButton=' [data-testid="check-upstream-charge"]'
  const quotaSelector=' [data-testid="upstream-charge-quota"]'
  const amountSelector=' [data-testid="upstream-charge-amount"]'
  const messageSelector=' [data-testid="upstream-charge-message"]'
  await send('Emulation.setDeviceMetricsOverride',{width:1180,height:1100,deviceScaleFactor:1,mobile:false})
  await until(()=>evaluate('!!document.querySelector('+JSON.stringify(positiveRow+checkButton)+')'),'charge button missing')
  await click(positiveRow+checkButton)
  await until(()=>evaluate('document.querySelector('+JSON.stringify(positiveRow+checkButton)+')?.disabled===true'),'charge button not disabled while checking')
  await until(()=>rowText(positiveRow+amountSelector,maximumQuota),'exact positive charge missing')
  assert(await rowText(positiveRow+quotaSelector,maximumQuota),'exact quota missing')
  assert(await rowText(positiveRow,'Whether upstream refunds are visible through this interface is unverified.'),'consumption gross-amount note missing')
  assert(!(await rowText(positiveRow,'$'+maximumQuota))&&!(await rowText(positiveRow,'¥'+maximumQuota)),'consumption incorrectly displayed as cash')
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
  // During the refresh the table can temporarily hide every row. Wait for
  // the surviving risk row to render again, not just the zero row to disappear.
  // Only then compare the exact number of list requests for this action.
  await until(async()=>taskListCalls>=listsBeforeZero+1&&await evaluate('!!document.querySelector('+JSON.stringify(positiveRow)+')&&!document.querySelector('+JSON.stringify(zeroRow)+')&&document.body.textContent.includes("Removed from this risk filter.")'),'zero check did not finish refreshing the risk list')
  assert(taskListCalls===listsBeforeZero+1,'zero confirmation must perform exactly one list refresh; observed '+(taskListCalls-listsBeforeZero))
  assert(positiveChecks===4&&zeroChecks===1,'filter must not trigger checks')
  await click('form input[type="checkbox"]')
  await until(()=>rowText(zeroRow+quotaSelector,'No upstream charge in the verified record'),'zero evidence did not survive refresh')
  console.log('PASS upstream charge check: explicit action, per-row progress, exact maximum quota and amount, unconfirmed preservation, conflict invalidation, recheck, zero/risk refresh')
  const failedProgressRow='[data-row-id="video_cccccccccccccccccccccccccccccccc"]'
  await until(()=>rowText(failedProgressRow+' [data-testid="video-task-progress"]','20%'),'failed task progress missing')
  assert(await rowText(failedProgressRow+' [data-testid="video-task-failure-message"]','maximum: 12'),'safe failure detail missing')
  // Verify the opened date picker, not just its closed trigger, at the two
  // smallest CSS widths in the existing matrix. Applying must issue one GET.
  for(const width of [320,256]){
    await send('Emulation.setDeviceMetricsOverride',{width,height:850,deviceScaleFactor:1,mobile:false})
    await sleep(350)
    await click('.video-task-date-picker .date-picker-trigger')
    await until(()=>evaluate('!!document.querySelector(".video-task-date-picker .date-picker-dropdown")'),'date picker not open')
    const fits=await evaluate(`(()=>{const root=document.querySelector('.video-task-date-picker .date-picker-dropdown');const nodes=[root,...root.querySelectorAll('input[type=date],button.date-picker-apply')];return nodes.length===4&&nodes.every(e=>{const r=e.getBoundingClientRect();return r.width>0&&r.left>=-1&&r.right<=innerWidth+1})&&document.documentElement.scrollWidth<=innerWidth+1})()`)
    assert(fits,'date picker overflow or inaccessible inputs at '+width)
    const dateInputs=await evaluate(`(()=>{const a=[...document.querySelectorAll('.video-task-date-picker input[type=date]')];return a.map(e=>{e.scrollIntoView({block:'center'});const r=e.getBoundingClientRect(),hit=document.elementFromPoint(r.left+r.width/2,r.top+r.height/2);return hit===e&&!e.disabled})})()`)
    assert(dateInputs.length===2&&dateInputs.every(Boolean),'date inputs cannot receive a pointer at '+width)
    const dates=width===320?['2026-11-21','2026-11-22']:['2026-11-23','2026-11-24']
    await setInput('.video-task-date-picker .date-picker-field:nth-of-type(1) input',dates[0])
    await setInput('.video-task-date-picker .date-picker-field:last-child input',dates[1])
    const before=taskListCalls
    const point=await evaluate(`(()=>{const e=document.querySelector('.video-task-date-picker .date-picker-apply');e.scrollIntoView({block:'center'});const r=e.getBoundingClientRect(),x=r.left+r.width/2,y=r.top+r.height/2;return e.contains(document.elementFromPoint(x,y))?{x,y}:null})()`)
    assert(point,'date Apply cannot receive pointer at '+width)
    await send('Input.dispatchMouseEvent',{type:'mousePressed',button:'left',clickCount:1,...point})
    await send('Input.dispatchMouseEvent',{type:'mouseReleased',button:'left',clickCount:1,...point})
    await until(()=>taskListCalls>=before+1,'date apply did not refresh')
    assert(lastVideoTaskQuery.get('start_date')===dates[0]&&lastVideoTaskQuery.get('end_date')===dates[1],'date Apply sent wrong range at '+width)
    await until(()=>evaluate('!!document.querySelector("[data-testid=video-task-data] [data-row-id]")'),'date apply did not display tasks')
    assert(taskListCalls===before+1,'date apply must issue one GET')
  }
  await matrix('video tasks','[data-testid="video-task-data"]',true)
  const netEntry={estimated_at_quantity:'0.80000000',maximum_estimate:'0.90000000',net_cost:'0.00000000',
    cost_difference:'-0.80000000',actual_profit:'0.69999999',estimated_profit:'-0.10000001',stats_cost:'0.00000000',stats_cost_source:'final_net',cost_source:'final_net',net_quality:'final',flags:[],reference_seconds:null,checked_at:time}
  tasks[0].billing_check={state:'verified',flags:[],can_review:true,settlement:netEntry,review:null}
  await navigate('/admin/video-tasks','[data-testid="video-net-check"]')
  assert(await rowText(originalCompletedRow+' [data-testid="video-task-cost"]','¥0.00000000'),'new exact net zero not rendered')
  assert(await rowText(originalCompletedRow+' [data-testid="video-task-profit"]','¥0.69999999'),'new exact actual profit not rendered')
  const beforeNetList=taskListCalls
  await click(originalCompletedRow+' [data-testid="video-net-check"]')
  await until(()=>rowText(originalCompletedRow+' [data-testid="video-billing-check"]','Verified cost or duration changed after settlement'),'new review alert not rendered')
  assert(netChecks===1&&taskListCalls===beforeNetList,'unfiltered net review must not automatically refresh')
  assert(await evaluate('document.documentElement.scrollWidth<=innerWidth+2'),'net verification page overflow')
  console.log('PASS net billing review: actual zero/precise profit, alert and no unfiltered reload')
  delete tasks[0].billing_check

  assert(matrices===114&&layoutFailures.length===0,'layout matrix '+matrices+'/114, failures '+layoutFailures.length+' (see FAIL layout results above)')
  console.log('PASS B10 admin original query ID and two-source bounded history: exact 128-character values, duplicate suppression, old records, desktop/mobile matrix')
  // Independent specification tab and one same-table presentation write.
  const specRoot='[data-testid="video-model-specs"]'
  const specTable='[data-testid="video-specs-table"]'
  const oldTasks=taskListCalls,oldCatalogReads=catalogReads
  await pointerClick('[data-testid="video-models-tab"]')
  await until(()=>rowText(specTable,catalogModels()[0].id),'admin video catalog was not loaded')
  assert(taskListCalls===oldTasks&&catalogReads===oldCatalogReads+1,'opening specifications must not request task list')
  assert(await rowText(specTable,'¥0.53'),'selling price missing')
  assert(await rowText(specTable,'Cost')&&await rowText(specTable,'Margin'),'admin catalog must show cost and margin')
  assert(await rowText(specTable,'¥0.20'),'admin cost missing')
  const manageClick=async text=>evaluate(`[...document.querySelectorAll('[role="dialog"] button')].find(b=>b.textContent.trim()===${JSON.stringify(text)}).click()`)
  await evaluate(`[...document.querySelectorAll('${specTable} button')].find(b=>b.textContent.trim()==='Manage').click()`)
  await manageClick('Note')
  await setInput('[role="dialog"] textarea','Fixture edited recommendation')
  await manageClick('Save')
  await until(()=>evaluate('!document.querySelector("[role=dialog]")'),'note dialog did not close')
  assert(catalogWrites===1&&catalogReads===oldCatalogReads+1,'note save must not re-read catalog')
  await evaluate(`[...document.querySelectorAll('${specTable} button')].find(b=>b.textContent.trim()==='Manage').click()`)
  await manageClick('Official comparison')
  await setInput('[data-testid="video-official-amount"]','1.06')
  assert(await evaluate(`(()=>{const fold=document.querySelector('[data-testid="video-official-discount"]');return fold?.readOnly && fold.value==='5'})()`),'official discount must be calculated from the site price')
  await manageClick('Save')
  await until(()=>evaluate('!document.querySelector("[role=dialog]")'),'official comparison dialog did not close')
  assert(catalogWrites===2&&catalogReads===oldCatalogReads+1,'official comparison save must not re-read catalog')
  const specsAppearance=async(dark,admin)=>{
   const result=await evaluate(`(()=>{
    const root=document.querySelector('${specRoot}');if(!root)return false;
    const style=getComputedStyle(root),tx=${JSON.stringify(dark?'rgb(243, 244, 246)':'rgb(23, 38, 62)')};
    const visible=x=>!!x&&x.getBoundingClientRect().width>0&&x.getBoundingClientRect().height>0&&getComputedStyle(x).display!=='none'&&getComputedStyle(x).visibility==='visible'&&Number(getComputedStyle(x).opacity)>0&&!!x.textContent.trim();
    const required=['.vm-title h2','.vm-table','tr.vm-row','.vm-amt b'];
    if(!required.every(s=>visible(root.querySelector(s)))||style.color!==tx)return false;
    if(getComputedStyle(root.querySelector('.vm-card')).backgroundColor!==${JSON.stringify(dark?'rgba(30, 41, 59, 0.5)':'rgb(255, 255, 255)')})return false;
    if(getComputedStyle(root.querySelector('.vm-amt b')).color!==tx)return false;
    if(${admin}){
     const stats=[...root.querySelectorAll('.vm-stat')];if(stats.length!==5||!stats.every(visible))return false;
     if(!visible(root.querySelector('td[data-label="Official price"]'))||!visible(root.querySelector('td[data-label="Official discount"]')))return false;
     if(!visible(root.querySelector('td[data-label="Cost"]'))||!visible(root.querySelector('td[data-label="Margin"]')))return false;
     if(root.querySelector('.vm-profit b')?.textContent.trim()!=='+165.0%')return false;
     if(getComputedStyle(root.querySelector('.vm-profit b')).color!==${JSON.stringify(dark?'rgb(74, 222, 128)':'rgb(22, 163, 74)')})return false;
    }
    return true;
   })()`)
   assert(result,'A11 '+(dark?'dark':'light')+' '+(admin?'admin':'customer')+' expected CSS colors, statistics and readable table content')
  }
  const specsLayout=async(label,fixed=false)=>{
    for(const width of [1440,1024,768,390]){
      await send('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false})
      if(fixed&&width===390)await evaluate(`document.querySelector('${specRoot} .vm-stack').style.cssText='table-layout:fixed;min-width:0;width:1800px'`)
      await sleep(150)
      assert(await evaluate('document.documentElement.scrollWidth<=innerWidth+2'),label+' page overflow '+width)
      assert(await evaluate(`(()=>{const root=document.querySelector('${specRoot}'),wraps=[...root.querySelectorAll('.vm-tablewrap')];return wraps.length===1&&!!root.querySelector('table.vm-stack')&&!!root.querySelector('tr.vm-row,tr.vm-issue')&&wraps.every(x=>x.scrollWidth<=x.clientWidth+2)})()`),label+' table missing or overflow '+width)
      if(fixed&&width===390)assert(await evaluate(`(()=>{const x=document.querySelector('${specRoot} .vm-stack');return x.style.width==='1800px'&&x.style.tableLayout==='fixed'&&['0','0px'].includes(x.style.minWidth)&&x.getBoundingClientRect().width<=document.querySelector('${specRoot}').clientWidth+2})()`),label+' fixed inline column width did not persist through the A15 check')
    }
  }
  const modalAppearance=async dark=>{
   assert(await evaluate(`(()=>{
    const dialog=document.querySelector('[role=dialog]');if(!dialog)return false;
    const tx=${JSON.stringify(dark?'rgb(243, 244, 246)':'rgb(23, 38, 62)')};
    const body=dialog.querySelector('.modal-body .vm'),footer=dialog.querySelector('.modal-footer .vm');
    const visible=x=>!!x&&x.getBoundingClientRect().width>0&&x.getBoundingClientRect().height>0&&getComputedStyle(x).visibility==='visible'&&Number(getComputedStyle(x).opacity)>0;
    return [body,footer,dialog.querySelector('.vm-name-main'),footer?.querySelector('button')].every(visible)&&getComputedStyle(body).color===tx&&getComputedStyle(footer).color===tx&&getComputedStyle(footer.querySelector('button')).color===tx;
   })()`),'A11 modal body and footer must be readable in the expected '+(dark?'dark':'light')+' CSS scope')
  }
  await evaluate("document.documentElement.classList.remove('dark')")
  await specsAppearance(false,true)
  await specsLayout('admin sale',true)
  await evaluate("document.documentElement.classList.add('dark')")
  await specsAppearance(true,true)
  await evaluate(`[...document.querySelectorAll('${specTable} button')].find(b=>b.textContent.trim()==='Manage').click()`)
  await manageClick('Note')
  assert(await evaluate('document.querySelector("[role=dialog] textarea").value==="Fixture edited recommendation"'),'saved management note missing')
  await modalAppearance(true)
  await manageClick('Lines & costs')
  assert(await rowText('[role="dialog"]','Fixture supply'),'line costs tab missing')
  assert(await rowText('[role="dialog"] .vm-sub-table','¥0.20'),'line cost rule amount missing')
  assert(await evaluate(`(()=>{const t=document.querySelector('[role=dialog] .vm-sub-table');return !!t&&t.querySelectorAll('thead th').length===5&&t.querySelectorAll('tbody tr').length===1&&[...t.querySelectorAll('th,td')].every(x=>x.getBoundingClientRect().width>0&&getComputedStyle(x).visibility==='visible')})()`),'line cost table not readable')
  await modalAppearance(true)
  await evaluate("document.documentElement.classList.remove('dark')")
  await modalAppearance(false)
  await manageClick('Close')
  await evaluate("document.documentElement.classList.remove('dark')")
  await evaluate(`[...document.querySelectorAll('${specRoot} [role=tab]')].find(b=>b.textContent.includes('To review')).click()`)
  await until(()=>rowText(specRoot,'old-video-price-card'),'pending price card missing')
  await specsLayout('admin pending',true)
  await navigate('/admin/video-tasks','[data-testid="video-task-data"] [data-row-id]')
  console.log('PASS A11/A15 admin specifications: sale/cost/margin, same-table management note, pending and 1440/1024/768/390 layouts including fixed column widths and dark dialog')

  // Real built settings page: the group and video grants are independent, explicit draft actions.
  await navigate('/admin/settings?tab=security','[aria-label="Admin access keys"] [data-test="create"]')
  const operatorRoot='[aria-label="Admin access keys"]'
  const operatorControl=name=>operatorRoot+' [data-test="'+name+'"]'
  const chooseOperatorGroup=()=>evaluate(`(()=>{const e=document.querySelector(${JSON.stringify(operatorControl('groups-0'))});for(const option of e.options)option.selected=option.value==='11';e.dispatchEvent(new Event('change',{bubbles:true}));})()`)
  const cancelOperator=()=>evaluate(`(()=>{const root=document.querySelector(${JSON.stringify(operatorRoot)});[...root.querySelectorAll('button')].find(b=>b.textContent.trim()==='Cancel').click();})()`)
  const editOperator=async()=>{await until(()=>evaluate(`(()=>{const root=document.querySelector(${JSON.stringify(operatorRoot)});const b=[...root.querySelectorAll('button')].find(b=>b.textContent.trim()==='Edit permissions');if(!b||b.disabled)return false;b.click();return true;})()`),'saved operator edit unavailable');await until(()=>evaluate(`!!document.querySelector(${JSON.stringify(operatorControl('name'))})`),'operator draft did not open')}
  await until(()=>evaluate(`!document.querySelector(${JSON.stringify(operatorControl('create'))}).disabled`),'operator configuration still loading')
  await click(operatorControl('create'))
  await chooseOperatorGroup()
  const videoGrant=operatorControl('video-full')
  const groupGrant=operatorControl('group-full-0')
  const checked=selector=>evaluate(`document.querySelector(${JSON.stringify(selector)}).checked`)
  await click(videoGrant)
  assert(await checked(videoGrant)&&!await checked(groupGrant),'video access must not select group access')
  await click(groupGrant)
  assert(operatorKeyWrites.length===0,'selecting permissions must only change the draft')
  await cancelOperator()
  await click(operatorControl('create'))
  assert(!await checked(videoGrant)&&!await checked(groupGrant)&&operatorKeyWrites.length===0,'canceled grants leaked into a fresh rule')
  await setInput(operatorControl('name'),'Scoped browser operator')
  await chooseOperatorGroup()
  await click(groupGrant)
  assert(await checked(groupGrant)&&!await checked(videoGrant),'group access must not select video access')
  await click(videoGrant)
  await click(operatorControl('save'))
  await until(()=>operatorKeyWrites.length===1,'original save did not persist operator rule')
  const verifyOperatorScope=(policy,video)=>{
    const [rule]=policy.rules
    assert(!policy.full_access&&JSON.stringify(policy.global_permissions)===JSON.stringify(video?['video.full']:[]),'unexpected global permissions')
    assert(policy.rules.length===1&&JSON.stringify(rule.permissions)==='["groups.full"]'&&JSON.stringify(rule.group_ids)==='[11]','group grant scope changed')
    assert(!rule.all_groups&&!rule.include_ungrouped&&!rule.account_types.length&&!rule.platforms.length,'unexpected account scope')
  }
  verifyOperatorScope(operatorKeyWrites[0].policy,true)
  await navigate('/admin/settings?tab=security',operatorControl('create'))
  await editOperator()
  assert(await checked(videoGrant)&&await checked(groupGrant)&&operatorKeyWrites.length===1,'both grants must survive reload after a single save')
  await click(videoGrant)
  await click(operatorControl('save'))
  await until(()=>operatorKeyWrites.length===2,'explicit video revocation was not saved')
  await navigate('/admin/settings?tab=security',operatorControl('create'))
  await editOperator()
  assert(!await checked(videoGrant)&&await checked(groupGrant)&&operatorKeyWrites.length===2,'video revocation must preserve group access on reload')
  verifyOperatorScope(operatorKeys[0].policy,false)
  await cancelOperator()
  console.log('PASS independent operator grants: cancel, single save, group scope, reload and video revocation')
  await navigate('/admin/video-tasks','[data-testid="video-task-data"] [data-row-id]')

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
  assert(await rowText('[data-testid="video-task-data"]','原查询号'),'Chinese original query ID label missing')
  assert(await rowText('[data-testid="video-status-ids"]','其他编号仅供排查，查询仍使用原号'),'Chinese diagnosis boundary missing')
  assert(await rowText(zeroRow+quotaSelector,'上游未扣费（核查记录为 0）'),'Chinese zero confirmation missing')
  await sleep(350)
  assert(await evaluate('document.documentElement.scrollWidth<=innerWidth+2'),'Chinese task page overflow')
  assert(positiveChecks===4&&zeroChecks===1,'language reload must not trigger checks')
  console.log('PASS upstream charge check Chinese locale: exact quota, amount, zero, button, gross note and page overflow check')
  await navigate('/admin/accounts','[data-testid="account-edit"]')
  await click('[data-testid="account-edit"]')
  await until(()=>rowText(bulkTools,'批量填写规格'),'Chinese bulk functionality missing')
  await selectBulkModels()
  await pointerClick(bulkTest('video-relay-open-bulk'))
  await checkBulkLayout(bulkTest('video-relay-bulk-editor'))
  await pointerClick(bulkTest('video-relay-bulk-cancel'))
  await pointerClick(bulkTest('video-relay-open-cost'))
  await until(()=>rowText(bulkTest('video-relay-cost-import'),'只填写成本，不修改售价'),'Chinese cost explanation missing')
  await checkBulkLayout(bulkTest('video-relay-cost-import'))
  await pointerClick(bulkTest('video-relay-cost-cancel'))
  assert(pricingPreviews.length===1,'locale or panel opening must not fetch costs')
  await until(()=>rowText(refSelector,'参考素材限制'),'Chinese reference limits missing')
  assert(await evaluate(`document.querySelector(${JSON.stringify(protocolSelector)})?.value==="path_bound"`),'Chinese protocol readback missing')
  assert(await rowText(refSelector,'参考图最多张数'),'Chinese reference controls missing')
  await checkBulkLayout(refSelector)
  console.log('PASS video bulk and cost Chinese controls and 1440/320/256 layouts')
  console.log('PASS Chinese reference configuration and 1440/320/256 layouts')
  // The same actual account editor: Gemini backup/quick-test fixture only.
  const oldAccount=account, oldGroup=group
  try{
    group={...group,platform:'gemini',name:'Gemini fixture',model_pricing:[]}
    account={...account,platform:'gemini',type:'apikey',name:'Gemini fallback account',credentials_status:{has_api_key:true}, credentials:{base_url:'https://provider.example.invalid',model_mapping:{'public-flash':'channel-A','public-pro':'channel-P'},model_mapping_order:['public-flash','public-pro'],gemini_model_fallbacks:{'public-flash':{enabled:true,targets:['channel-B','channel-D'],revision:'fixture-1'}}},extra:{},gemini_fallback_runtime:{'public-flash':'channel-D'}}
    await send('Emulation.setDeviceMetricsOverride',{width:1440,height:1100,deviceScaleFactor:1,mobile:false})
    await navigate('/admin/accounts','[data-testid="account-edit"]')
    await click('[data-testid="account-edit"]')
    const panel='[data-testid="gemini-fallback-panel"]'
    const main='[data-testid="quick-model-test"][data-target="channel-A"]'
    const alternate='[data-testid="quick-model-test"][data-target="channel-B"]'
    await until(()=>evaluate('!!document.querySelector('+JSON.stringify(main)+')'),'Gemini mapping row missing')
    assert(await evaluate('!document.querySelector('+JSON.stringify(panel)+')'),'fallback must not expand by default')
    assert(await evaluate('!document.querySelector('+JSON.stringify(main+' [role="status"]')+')&&!document.querySelector('+JSON.stringify(main+' details')+')'),'untested model reserved a result')
    await click('[data-testid="gemini-fallback-toggle"][data-mapping="public-flash"]')
    await until(()=>evaluate('!!document.querySelector('+JSON.stringify(panel)+')'),'fallback panel missing')
    assert(await rowText(panel,'当前优先使用'),'preferred target state missing')
    await click(main+' [data-testid="quick-model-test-button"]')
    await click(alternate+' [data-testid="quick-model-test-button"]')
    await until(()=>evaluate('!!document.querySelector('+JSON.stringify(main+' [data-testid="quick-model-test-error"]')+')&&!!document.querySelector('+JSON.stringify(alternate+' [data-testid="quick-model-test-success"]')+')'),'parallel test results not bound to their model rows')
    assert(geminiQuickTests.length===2,'quick tests must send two explicitly selected targets only')
    assert(await rowText(main,'No available channel'),'row error missing')
    await send('Emulation.setDeviceMetricsOverride',{width:360,height:850,deviceScaleFactor:1,mobile:true})
    await sleep(150)
    assert(await evaluate(`(()=>{const p=document.querySelector('${panel}');return p&&p.scrollWidth<=p.clientWidth+2})()`),'Gemini fallback panel overflow on narrow viewport')
    await send('Emulation.setDeviceMetricsOverride',{width:1440,height:1100,deviceScaleFactor:1,mobile:false})
    await evaluate(`document.querySelectorAll('${panel} button[aria-label="上移目标"]')[1].click()`)
    await click('button[form="edit-account-form"][type="submit"]')
    await until(()=>changes.some(x=>x.kind==='account'&&x.input.credentials?.model_mapping?.['public-flash']==='channel-B'),'Gemini reordered primary not persisted')
    const saved=changes.filter(x=>x.kind==='account').at(-1).input.credentials
    assert(saved.model_mapping['public-flash']==='channel-B'&&saved.gemini_model_fallbacks['public-flash'].targets[0]==='channel-A','Gemini primary map must remain one string with separately ordered fallback targets')
    console.log('PASS Gemini same-account primary/fallback editor, concurrent quick tests and narrow viewport')
  }finally{
    account=oldAccount;group=oldGroup
  }



  // Real built editor against the isolated persisted-round HTTP fixture.
  // Physical first-send timing and connection concurrency are separately
  // verified by TestManualWhitelistDirectStart... using the real Go stack.
  {
    const savedAccount=account,savedGroup=group
    whitelistFixtureEnabled=true;whitelistFixture=null
    try{
      group={...group,platform:'gemini',name:'Whitelist fixture',model_pricing:[]}
      account={...account,platform:'gemini',type:'apikey',name:'Whitelist lifecycle fixture',saved_whitelist_testable_count:13,credentials_status:{has_api_key:true},credentials:{base_url:'https://provider.example.invalid',intercept_warmup_requests:false,model_mapping:Object.fromEntries(whitelistFixtureModels.map(model=>[model,model])),model_mapping_order:whitelistFixtureModels},extra:{}}
      await send('Emulation.setDeviceMetricsOverride',{width:1440,height:1100,deviceScaleFactor:1,mobile:false})
      await navigate('/admin/accounts','[data-testid="account-edit"]')
      await click('[data-testid="account-edit"]')
      const view='[data-testid="whitelist-manual-run"]'
      const start='[data-testid="whitelist-test-all"]'
      await until(()=>evaluate('document.querySelector('+JSON.stringify(start)+')?.disabled===false'),'background start unavailable')
      const clickedAt=Date.now()
      await click(start)
      await until(()=>evaluate('document.querySelector('+JSON.stringify(view)+')?.dataset.runId==="browser-run-1"'),'no real accepted state within five seconds',5000)
      assert(Date.now()-clickedAt<5000&&whitelistFixtureStarts===1,'click must acknowledge the actual accepted round promptly')
      assert(whitelistFixture.plan.batch.models.filter(row=>row.status==='running').length===10,'accepted concurrency projection')
      await click('[data-testid="model-restriction-mapping"]')
      await click('[data-testid="model-restriction-whitelist"]')
      assert(await evaluate('document.querySelector('+JSON.stringify(view)+')?.dataset.runId==="browser-run-1"'),'tab switching discarded the round')
      await click('[data-testid="whitelist-remove-model"][data-model="gemini-fixture-0"]')
      assert(await rowText('[data-testid="whitelist-other-models"]','已从草稿移除，测试记录保留'),'draft removal erased result ownership')
      assert(await evaluate('document.querySelector('+JSON.stringify(start)+')?.disabled===true'),'draft removal exposed a second immediate batch')
      await click('[data-testid="account-edit-cancel"]')
      await click('[data-testid="account-edit"]')
      await until(()=>evaluate('document.querySelector('+JSON.stringify(view)+')?.dataset.runId==="browser-run-1"'),'reopen lost the accepted round')
      // A saved form reload retains the same account identity and its sessions.
      await click('[data-tour="account-form-submit"]')
      await until(()=>evaluate('!document.querySelector("[data-tour=account-form-submit]")?.getClientRects().length'),'account save did not close')
      await click('[data-testid="account-edit"]')
      await until(()=>evaluate('document.querySelector('+JSON.stringify(view)+')?.dataset.runId==="browser-run-1"'),'same-ID save/reload lost the round')
      assert(whitelistFixtureStarts===1,'navigation or saving submitted another chargeable start')
      await click('[data-testid="whitelist-stop-run"]')
      await until(()=>whitelistFixtureStops===1,'stop POST missing')
      await until(()=>rowText(view,'等待已开始的 10 项结束'),'no truthful stopping count')
      endWhitelistFixture(true)
      await click('[data-testid="whitelist-refresh-run"]')
      await until(()=>rowText(view,'管理员已停止后续测试'),'explicit stop reason missing')
      await until(()=>evaluate('document.querySelector('+JSON.stringify(start)+')?.disabled===false'),'terminal round stayed falsely busy')
      await click(start)
      await until(()=>whitelistFixtureStarts===2,'explicit second start missing')
      await until(()=>evaluate('document.querySelector('+JSON.stringify(view)+')?.dataset.runId==="browser-run-2" && document.querySelector("[data-testid=whitelist-refresh-run]")?.disabled===false'),'second start response not yet accepted')
      endWhitelistFixture(false)
      await click('[data-testid="whitelist-refresh-run"]')
      await until(()=>evaluate('document.querySelector("[data-testid=whitelist-apply-filter]")?.disabled===false'),'partial filtering blocked by unknown rows')
      await click('[data-testid="whitelist-apply-filter"]')
      await until(()=>evaluate('!!document.querySelector("[data-testid=whitelist-filter-applied]")'),'explicit filter not applied')
      assert(!await evaluate('!!document.querySelector("[data-testid=whitelist-remove-model][data-model=gemini-fixture-1]")'),'twice-failed row retained in draft')
      assert(await evaluate('!!document.querySelector("[data-testid=whitelist-remove-model][data-model=gemini-fixture-2]")'),'unknown row was wrongly deleted')
      await click('[data-tour="account-form-submit"]')
      await until(()=>changes.some(change=>change.kind==='account'&&change.input.run_id==='browser-run-2'),'filtered update lost its run binding')
      const input=changes.filter(change=>change.kind==='account'&&change.input.run_id==='browser-run-2').at(-1).input
      assert(!Object.hasOwn(input.credentials.model_mapping,'gemini-fixture-1')&&Object.hasOwn(input.credentials.model_mapping,'gemini-fixture-2'),'saved partial filter did not preserve unknowns')
      console.log('PASS whitelist click acknowledgement <5s, 10 claimed rows, tabs/delete/close/same-ID save, stop drain and partial apply/save; starts='+whitelistFixtureStarts+' stops='+whitelistFixtureStops)

      whitelistFixture.supports_draft_models=true
      await until(()=>evaluate('!document.querySelector("[data-tour=account-form-submit]")?.getClientRects().length'),'filtered update stayed open')
      await pointerClick('[data-testid="account-edit"]')
      const syncUpstream='#edit-account-form [data-testid="sync-upstream-models"]'
      const syncsBefore=whitelistFixtureSyncs
      await pointerClick(syncUpstream)
      await until(()=>whitelistFixtureSyncs===syncsBefore+1,'reopened editor did not send one model sync request')
      const candidateRemove=`[data-testid="whitelist-remove-model"][data-model="${whitelistFixtureCandidate}"]`
      const candidateResult=`div:has(> ${candidateRemove}) > [data-testid="whitelist-model-batch-result"][data-model="${whitelistFixtureCandidate}"]`
      const candidateInHistory=`[data-testid="whitelist-other-models"] [data-model="${whitelistFixtureCandidate}"]`
      await until(()=>evaluate('!!document.querySelector('+JSON.stringify(candidateRemove)+')'),'synced candidate missing from whitelist')
      await click('[data-testid="whitelist-remove-model"][data-model="gemini-fixture-2"]')
      const savesBeforeDraft=changes.filter(change=>change.kind==='account').length
      await until(()=>evaluate('document.querySelector('+JSON.stringify(start)+')?.disabled===false'),'draft start unavailable')
      await click(start)
      await until(()=>rowText(candidateResult,'成功'),'synced candidate result did not appear in its row')
      assert(whitelistFixtureStarts===3&&changes.filter(change=>change.kind==='account').length===savesBeforeDraft,'draft testing must send one start and no update')
      assert(!await rowText(view,whitelistFixtureCandidate),'current candidate result duplicated in the header')
      const columns=()=>evaluate('getComputedStyle(document.querySelector('+JSON.stringify(candidateRemove)+').parentElement.parentElement).gridTemplateColumns.split(" ").length')
      assert(await columns()===2,'desktop whitelist entries should use two columns')
      await send('Emulation.setDeviceMetricsOverride',{width:390,height:900,deviceScaleFactor:1,mobile:false})
      await until(async()=>await columns()===1,'narrow whitelist entries should use one column')
      await pointerClick(candidateResult+' > summary')
      assert(await evaluate('document.querySelector('+JSON.stringify(candidateResult)+').open'),'long candidate result is not operable on a narrow screen')
      const backup=`[data-testid="gemini-fallback-toggle"][data-mapping="${whitelistFixtureCandidate}"]`
      const panel='[data-testid="gemini-fallback-panel"]'
      await pointerClick(backup)
      await until(()=>rowText(panel,whitelistFixtureCandidate),'long candidate backup panel did not open')
      await pointerClick(backup)
      await until(()=>evaluate('!document.querySelector('+JSON.stringify(panel)+')'),'long candidate backup panel did not close')
      const quickTest=`[data-testid="quick-model-test"][data-target="${whitelistFixtureCandidate}"]`
      await pointerClick(quickTest+' [data-testid="quick-model-test-button"]')
      await until(()=>evaluate('!!document.querySelector('+JSON.stringify(quickTest+' [data-testid="quick-model-test-success"]')+')'),'long candidate quick test was not operable')
      await pointerClick(candidateRemove)
      assert(!await evaluate('document.querySelector('+JSON.stringify(candidateRemove)+')'),'long candidate remove was not operable')
      assert(await rowText(candidateInHistory,whitelistFixtureCandidate),'removed candidate result was lost')
      await pointerClick(syncUpstream)
      await until(()=>rowText(candidateResult,'成功'),'candidate result was not restored to its row')
      assert(!await evaluate('document.querySelector('+JSON.stringify(candidateInHistory)+')'),'restored candidate also remained in the collapsed results')
      await click('[data-tour="account-form-submit"]')
      await until(()=>changes.filter(change=>change.kind==='account').length===savesBeforeDraft+1,'ordinary update did not save the selected draft once')
      const draftUpdate=changes.filter(change=>change.kind==='account').at(-1).input
      assert(draftUpdate.credentials.model_mapping[whitelistFixtureCandidate]===whitelistFixtureCandidate&&!Object.hasOwn(draftUpdate.credentials.model_mapping,'gemini-fixture-2')&&!draftUpdate.run_id,'draft update lost the selection or used a filter binding')
    }finally{whitelistFixtureEnabled=false;whitelistFixture=null;account=savedAccount;group=savedGroup}
  }

  // The existing task table checks above also cover the managed states in
  // both desktop rows and mobile cards. Confirm original storage settings
  // save/reload using the real Backup tab and the isolated HTTP fixture.
  await send('Emulation.setDeviceMetricsOverride',{width:1440,height:1100,deviceScaleFactor:1,mobile:false})
  await evaluate('localStorage.setItem("admin_guide_1_admin_v4_interactive","true")')
  await navigate('/admin/settings','#settings-tab-backup')
  await until(()=>evaluate(`Array.from(document.querySelectorAll('button')).some(button=>button.textContent.trim()==='添加菜单项'&&button.getClientRects().length>0)`),'custom-menu settings no longer visible')
  assert(await evaluate('!document.querySelector("[data-guide-settings]")'),'retired ordinary guide settings card is still mounted')
  await click('[data-tour="header-user-menu"]')
  await until(()=>evaluate(`Array.from(document.querySelectorAll('button')).some(button=>button.textContent.trim()==='重新查看新手引导'&&button.getClientRects().length>0)`),'original administrator replay entry is missing')
  await click('[data-tour="header-user-menu"]')
  console.log('PASS ordinary guide settings removed; custom-menu settings and administrator replay entry retained')
  const wsCard='[data-testid="ws-ingress-settings"]'
  await click('#settings-tab-gateway')
  await until(()=>evaluate(`document.querySelector(${JSON.stringify(wsCard)}+' #ws-first-timeout')?.placeholder==='120'`),'WS settings not rendered with default')
  const beforeWSSettingsRead=wsConfigReads
  await setInput('#ws-first-timeout','60')
  await evaluate('document.querySelector("#ws-first-timeout").focus()')
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Enter',code:'Enter',windowsVirtualKeyCode:13})
  await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Enter',code:'Enter',windowsVirtualKeyCode:13})
  await sleep(150)
  assert(wsConfigSaves===0&&wsGeneralSaves===0,'Enter leaked to global settings submission')
  await click('[data-testid="ws-settings-save"]')
  await until(()=>wsConfigSaves===1,'WS settings dedicated PUT missing')
  await until(()=>rowText(wsCard,'60'),'WS settings updated value missing')
  assert(wsConfigReads===beforeWSSettingsRead&&wsGeneralSaves===0,'WS settings save added global read or write')
  await send('Emulation.setDeviceMetricsOverride',{width:390,height:850,deviceScaleFactor:1,mobile:false})
  await evaluate('document.documentElement.classList.add("dark");document.querySelector("#ws-first-timeout").scrollIntoView({block:"center"})')
  await sleep(150)
  assert(await evaluate(`(()=>{const e=document.querySelector(${JSON.stringify(wsCard)}),r=e.getBoundingClientRect();return r.width>0&&r.left>=-1&&r.right<=innerWidth+1})()`),'WS settings overflow in narrow dark viewport')
  wsConfigFailure=true
  await setInput('#ws-first-timeout','45')
  await click('[data-testid="ws-settings-save"]')
  await until(()=>rowText(wsCard,'fixture save failure'),'WS settings failure feedback missing')
  assert(wsConfig.effective.first_message_timeout_seconds===60&&wsConfigSaves===2&&wsGeneralSaves===0,'WS settings failure corrupted applied value')
  wsConfigFailure=false
  await evaluate('document.documentElement.classList.remove("dark")')
  await send('Emulation.setDeviceMetricsOverride',{width:1440,height:1100,deviceScaleFactor:1,mobile:false})
  console.log('PASS WS settings browser: default, independently saved values, Enter isolation, narrow dark and failure')
  const storageCard='[data-testid="media-storage-settings"]'
  const storageTest=name=>storageCard+' [data-testid="'+name+'"]'
  await click('#settings-tab-backup')
  await until(()=>evaluate(`(()=>{const root=document.querySelector(${JSON.stringify(storageCard)});return root?.getClientRects().length&&root.querySelector('input[data-testid="image-storage-public-url"]')?.value==="https://images.example.invalid"})()`),'media storage settings did not load')
  assert(await rowText(storageCard,'图片与视频对象存储'),'Chinese media storage title missing')
  for(const label of ['视频成片转存（可选）','不转存 · 用户经主站下载','转存至 S3 · 保留 7 天','单独填写 S3 连接参数不会启用转存','私有、非版本化且无保留锁','生命周期过期兜底','测试连接不能证明','重载全部实例'])assert(await rowText(storageCard,label),'media storage operating condition missing '+label)
  assert(await evaluate(`!!document.querySelector(${JSON.stringify(storageTest('video-storage-public-warning'))})`),'public image URL warning missing')
  async function requireStorageLayout(width){
    await send('Emulation.setDeviceMetricsOverride',{width,height:880,deviceScaleFactor:1,mobile:false})
    await sleep(400)
    const layout=await evaluate(`(()=>{const root=document.querySelector(${JSON.stringify(storageCard)}),r=root.getBoundingClientRect();return {width:innerWidth,doc:document.documentElement.scrollWidth,outside:[...root.querySelectorAll("input,button,label,p")].filter(e=>e.getClientRects().length).map(e=>e.getBoundingClientRect()).filter(v=>v.width>0&&(v.left<r.left-2||v.right>r.right+2)).length}})()`)
    assert(layout.width===width&&layout.doc<=width+2&&layout.outside===0,'media storage layout '+JSON.stringify(layout))
  }
  async function saveVideoSwitch(expected){
    const beforeReads=storageReads,beforeSaves=storageSaves
    const selected=storageTest(expected?'video-storage-archive-s3':'video-storage-no-archive')
    const beforeSaved=await evaluate(`document.querySelector(${JSON.stringify(storageTest('video-storage-saved-state'))}).textContent`)
    await pointerClick(selected)
    assert(await evaluate(`document.querySelector(${JSON.stringify(storageTest('image-storage-enabled'))}).checked===false`),'video choice changed image setting')
    assert(storageSaves===beforeSaves&&storageReads===beforeReads,'video choice persisted without save')
    assert(await evaluate(`document.querySelector(${JSON.stringify(selected)}).getAttribute("aria-pressed")==="true"&&document.querySelector(${JSON.stringify(storageTest('video-storage-saved-state'))}).textContent===${JSON.stringify(beforeSaved)}&&!!document.querySelector(${JSON.stringify(storageTest('video-storage-unsaved'))})`),'video choice failed to distinguish draft from saved state')
    await pointerClick(storageTest('media-storage-save'))
    await until(()=>storageSaves===beforeSaves+1&&storageReads===beforeReads+1,'storage save and reload did not use original API')
    await until(()=>evaluate(`document.querySelector(${JSON.stringify(selected)}).getAttribute("aria-pressed")==="true"&&!document.querySelector(${JSON.stringify(storageTest('video-storage-unsaved'))})&&!document.querySelector(${JSON.stringify(storageTest('media-storage-save'))}).disabled`),'storage choice persistence not displayed')
    assert(storageConfig.video_storage_enabled===expected,'storage choice was not persisted')
    assert(await rowText(storageTest('video-storage-saved-state'),expected?'已保存设置：转存至 S3（保留 7 天）':'已保存设置：不转存'),'saved archive status incorrect')
  }
  const referenceCard='[data-testid="reference-media-card"]'
  const referenceTest=name=>referenceCard+' [data-testid="reference-media-'+name+'"]'
  await until(()=>evaluate(`document.querySelector(${JSON.stringify(referenceTest('max_site_bytes'))})?.value==="8000"&&!document.querySelector(${JSON.stringify(referenceTest('save'))})?.disabled`),'reference media config did not load in MB')
  for(const [field,value] of Object.entries({max_video_bytes:'220',max_audio_bytes:'60',max_batch_bytes:'3000',max_user_bytes:'4000',max_site_bytes:'8000',max_user_items:'60',max_site_items:'1000'})){
    assert(await evaluate(`document.querySelector(${JSON.stringify(referenceTest(field))})?.value===${JSON.stringify(value)}`),'reference media capacity/quantity display incorrect '+field)
  }
  for(const label of ['视频单文件上限（MB）','音频单文件上限（MB）','单批总大小上限（MB）','每用户未清理总大小上限（MB）','全站未清理总大小上限（MB）'])assert(await rowText(referenceCard,label),'reference media MB label missing '+label)
  const usageSelector=referenceTest('usage')
  assert(await rowText(usageSelector,'未清理预留 2.8 GB、20 份、1 批'),'reference media reserved usage display incorrect')
  assert(await rowText(usageSelector,'已确认 60 MB、1 份；异常批次 0'),'reference media confirmed usage display incorrect')
  assert(!await rowText(usageSelector,'GB B')&&!await rowText(usageSelector,'MB B'),'reference media usage displayed a duplicated unit')
  assert(await rowText(referenceCard,'视频参考素材上传'),'reference media Chinese title missing')
  assert(await evaluate(`(()=>{const card=document.querySelector(${JSON.stringify(referenceCard)}),root=document.querySelector('[data-testid="media-storage-settings"]');return !!root?.contains(card)&&!['endpoint','region','bucket','prefix','access_key_id','secret'].some(k=>card.querySelector('[data-testid="reference-media-'+k+'"]'))})()`),'reference media must be a section with no repeated connection fields')
  async function requireReferenceLayout(width){
    await send('Emulation.setDeviceMetricsOverride',{width,height:880,deviceScaleFactor:1,mobile:false})
    await sleep(400)
    const layout=await evaluate(`(()=>{const root=document.querySelector(${JSON.stringify(referenceCard)}),r=root.getBoundingClientRect();return {doc:document.documentElement.scrollWidth,outside:[...root.querySelectorAll("input,button,label,p")].filter(e=>e.getClientRects().length).map(e=>e.getBoundingClientRect()).filter(v=>v.width>0&&(v.left<r.left-2||v.right>r.right+2)).length}})()`)
    assert(layout.doc<=width+2&&layout.outside===0,'reference media layout '+JSON.stringify(layout))
  }
  await requireStorageLayout(1440)
  await requireReferenceLayout(1440)
  const priorImageSaves=storageSaves,priorReferenceReads=referenceMediaReads
  await pointerClick(referenceTest('enabled'))
  await pointerClick(referenceTest('save'))
  await until(()=>referenceMediaSaves===1&&referenceMediaConfig.enabled===true,'independent reference media save missing')
  assert(storageSaves===priorImageSaves&&referenceMediaReads===priorReferenceReads,'reference media save changed image storage or redundantly reloaded')
  await saveVideoSwitch(true)
  await send('Page.reload')
  await until(()=>evaluate('!!document.querySelector("#settings-tab-backup")'),'settings route did not reopen')
  await click('#settings-tab-backup')
  await until(()=>evaluate(`document.querySelector(${JSON.stringify(storageTest('video-storage-archive-s3'))})?.getAttribute("aria-pressed")==="true"`),'saved storage choice was not restored')
  await requireStorageLayout(320)
  await until(()=>evaluate(`document.querySelector(${JSON.stringify(referenceTest("enabled"))})?.checked===true`),"reference media saved state was not restored")
  await requireReferenceLayout(320)
  await saveVideoSwitch(false)
  console.log("PASS shared media storage with independent reference policy, MB display, readable usage, exact byte values and desktop/narrow layout")
  await send('Emulation.setDeviceMetricsOverride',{width:1440,height:1100,deviceScaleFactor:1,mobile:false})
  console.log('PASS image and video object storage: independent switch, private-prefix warning, original save/reopen, desktop and narrow layout')

  // The old admin matrix and its Chinese checks above remain independent.
  const videoPage='[data-testid="my-videos-page"]'
  const videoData='[data-testid="my-videos-data"]'
  const videoTest=name=>`${videoPage} [data-testid="${name}"]`
  const videoRow=row=>`${videoData} [data-row-id="${row.id}"]`
  const videoRowTest=(row,name)=>`${videoRow(row)} [data-testid="${name}"]`
  const words={
    en:{stage:['Queued locally','Queue timed out, refund pending','Not sent, processing','Confirming submission','Accepted, waiting to generate','Generating','Completed','Failed, refunded'],billing:{held:'Frozen',charged:'Charged',refunded:'Refunded'},deleted:' (Deleted)',missing:id=>`Original Key #${id} (deleted or unavailable)`,queue:'Local queue position: 7',elapsed:'Elapsed: ',duration:'Total elapsed: 0:00:37',progress:p=>`Progress: ${p}%`,download:'Download',retention:'Download promptly; the video may become unavailable after the provider’s retention period.',stored:'Stored by this site until',unstored:'Not stored by this site; the original provider may expire earlier',expired:'Retention period ended'},
    zh:{stage:['本站排队中','排队已超时，等待退款确认','未发出，正在处理','提交待确认','已受理，等待生成','生成中','已完成','已失败，已退回'],billing:{held:'冻结',charged:'实扣',refunded:'已退回'},deleted:' (已删除)',missing:id=>`原 Key #${id}（已删除或不可用）`,queue:'本站等待第 7 位',elapsed:'已用时间：',duration:'总耗时：0:00:37',progress:p=>`进度：${p}%`,download:'下载',retention:'成片暂由原线路保存，请尽快下载；过期可能无法取回。',stored:'本站已保存，保留至',unstored:'尚未保存到本站，暂从原线路取片，可能提前失效',expired:'已超过7天保留期'}
  }
  async function waitVideoRows(rows){
    await until(()=>evaluate(`(()=>{const root=document.querySelector(${JSON.stringify(videoData)});return !!root&&JSON.stringify([...root.querySelectorAll('[data-row-id]')].map(row=>row.getAttribute('data-row-id')))===${JSON.stringify(JSON.stringify(rows.map(row=>row.id)))}&&!document.querySelector(${JSON.stringify(videoTest('videos-refresh'))})?.disabled})()`),'unexpected video page rows or loading state')
  }
  // Actual pointer events, not hidden-element .click(): scroll the target
  // into view and require Chrome's hit test to resolve to the intended link
  // or control. Used for paging, mobile download and ordinary user navigation.
  async function pointerClick(selector){
    let diagnostic,previousTarget
    const target=await until(async()=>{
      diagnostic=await evaluate(`(()=>{
        const e=document.querySelector(${JSON.stringify(selector)})
        const context={bodyClass:document.body.className,scrollY,docHeight:document.scrollingElement.scrollHeight,windowHeight:innerHeight}
        if(!e||e.disabled)return {...context,missing:!e,disabled:!!e?.disabled}
        const overlay=e.closest('.modal-overlay')
        if(overlay&&[...overlay.classList].some(name=>/^modal-(enter|leave)-/.test(name)))return {...context,transitioning:true}
        e.scrollIntoView({block:'center',inline:'center',behavior:'instant'})
        const r=e.getBoundingClientRect(),rect={left:r.left,top:r.top,right:r.right,bottom:r.bottom}
        const left=Math.max(0,r.left),right=Math.min(innerWidth,r.right),top=Math.max(0,r.top),bottom=Math.min(innerHeight,r.bottom)
        if(right<=left||bottom<=top)return {...context,rect,offscreen:true}
        const x=(left+right)/2,y=(top+bottom)/2,hit=document.elementFromPoint(x,y)
        return {...context,rect,pointerEvents:getComputedStyle(e).pointerEvents,hit:hit?.tagName,hitClass:typeof hit?.className==='string'?hit.className.slice(0,120):undefined,target:hit&&(hit===e||e.contains(hit))?{x,y}:null}
      })()`)
      const current=diagnostic?.target
      // A real pointer click must use a stable hit-test position after the
      // modal and scrolling settle; never bypass the actual control.
      const stable=current&&previousTarget&&Math.abs(current.x-previousTarget.x)<1&&Math.abs(current.y-previousTarget.y)<1
      previousTarget=current
      return stable?current:null
    },'control not pointer-accessible: '+selector).catch(error=>{throw new Error(error.message+' '+JSON.stringify(diagnostic))})
    await send('Input.dispatchMouseEvent',{type:'mousePressed',button:'left',clickCount:1,...target})
    await send('Input.dispatchMouseEvent',{type:'mouseReleased',button:'left',clickCount:1,...target})
  }
  async function videoLayout(rows,locale,width){
    const lang=words[locale],desktop=width>=768
    const expected=rows.map(row=>({id:row.id,stage:lang.stage[stages.indexOf(row.display_stage)],key:row.api_key_name?row.api_key_name+(row.api_key_deleted?lang.deleted:''):lang.missing(row.api_key_id),amount:row.billing?[ (locale==='zh'?'最高冻结':'Maximum frozen')+' ¥'+row.billing.maximum_amount,...(row.billing.charged_amount===null?[]:[(locale==='zh'?'实际消费':'Actual charge')+' ¥'+row.billing.charged_amount]),...(row.billing.refunded_amount===null?[]:[(locale==='zh'?'已退回':'Refunded')+' ¥'+row.billing.refunded_amount]) ]:lang.billing[row.billing_state]+' ¥'+row.amount,queue:row.queue_position===null?null:lang.queue,elapsed:row.billing_state==='held'?lang.elapsed:lang.duration,held:row.billing_state==='held',progress:lang.progress(row.progress),failure:row.error?.message??null,download:row.can_download?lang.download:null,retention:row.retention_state==='stored'?lang.stored:row.retention_state==='expired'?lang.expired:['pending','failed'].includes(row.retention_state)?lang.unstored:row.can_download?lang.retention:null}))
    return evaluate(`(()=>{
      const root=document.querySelector(${JSON.stringify(videoPage)})
      const data=document.querySelector(${JSON.stringify(videoData)})
      if(!root||!data)return {missing:true}
      const desktop=${desktop},bounds=root.getBoundingClientRect(),failures=[]
      const visible=e=>{if(!e)return false;const s=getComputedStyle(e),r=e.getBoundingClientRect();return s.display!=='none'&&s.visibility!=='hidden'&&r.width>0&&r.height>0}
      const outside=(e,r)=>{const b=e.getBoundingClientRect();return b.left<r.left-2||b.right>r.right+2}
      const text=(e)=>e?.textContent.trim()??null
      if(innerWidth!==${width}||!!data.querySelector('table')!==desktop||!!data.querySelector('[data-row-id] [data-field="amount"]')===desktop)failures.push('desktop/mobile switch')
      if(!visible(root)||bounds.width<1||bounds.left<0||bounds.right>innerWidth+2||document.documentElement.scrollWidth>innerWidth+2)failures.push('page overflow')
      for(const e of root.querySelectorAll('input,button,label')){
        if(visible(e)&&(!desktop||!data.contains(e))&&outside(e,bounds))failures.push('control outside page: '+text(e))
      }
      for(const row of ${JSON.stringify(expected)}){
        const card=data.querySelector('[data-row-id="'+row.id+'"]')
        if(!card){failures.push(row.id+': missing');continue}
        const cell=name=>card.querySelector('[data-testid="'+name+'"]')
        for(const [name,value] of [['video-request-id',row.id],['video-stage',row.stage],['video-row-key',row.key],['video-amount',row.amount],['video-queue',row.queue],['video-failure',row.failure],['video-download',row.download]]){
          const e=cell(name)
          if((Array.isArray(value)?!value.every(part=>text(e)?.includes(part)):text(e)!==value)||(value!==null&&!visible(e)))failures.push(row.id+': '+name)
        }
        const elapsed=text(cell('video-elapsed'))
        if(!elapsed||(row.held?!elapsed.startsWith(row.elapsed):elapsed!==row.elapsed)||!card.textContent.includes(row.progress)||!card.textContent.includes('5s · 1440p')||!card.textContent.includes('video-public'))failures.push(row.id+': timing / progress / model')
        const retention=text(cell('video-retention'))
        if(row.retention===null?retention!==null:!retention?.startsWith(row.retention))failures.push(row.id+': retention notice')
        if(desktop){
          // A desktop table may scroll inside its own wrapper, but its text
          // and controls must not spill into adjacent table cells.
          for(const td of card.querySelectorAll('td'))if(td.scrollWidth>td.clientWidth+2)failures.push(row.id+': desktop cell overflow')
        }else{
          const r=card.getBoundingClientRect()
          if(outside(card,bounds)||card.scrollWidth>card.clientWidth+2)failures.push(row.id+': mobile card overflow')
          for(const e of card.querySelectorAll('[data-testid],button,[data-field]'))if(visible(e)&&outside(e,r))failures.push(row.id+': mobile field overflow '+e.getAttribute('data-testid'))
        }
      }
      for(const forbidden of ['provider.example.invalid','fixture-task','fixture-only-placeholder','upstream_cost','upstream_task_id'])if(root.textContent.includes(forbidden))failures.push('unrelated private fixture field rendered')
      const docWidth=document.documentElement.scrollWidth
      // Keep the existing page-overflow assertion; on failure report only
      // unclipped elements, not the intended horizontally scrolling table.
      const overflowCandidates=docWidth>innerWidth+2?[...document.querySelectorAll('body *')].filter(visible).flatMap(e=>{
        const v=e.getBoundingClientRect()
        if(v.right<=innerWidth+2)return []
        for(let a=e.parentElement;a&&a!==document.body;a=a.parentElement){
          if(['auto','scroll','hidden','clip'].includes(getComputedStyle(a).overflowX)){
            const r=a.getBoundingClientRect()
            if(r.left>=-2&&r.right<=innerWidth+2)return []
          }
        }
        return [{tag:e.tagName,classes:typeof e.className==='string'?e.className.slice(0,100):undefined,left:Math.round(v.left),right:Math.round(v.right)}]
      }).slice(0,12):[]
      return {width:innerWidth,docWidth,rootWidth:bounds.width,failures,overflowCandidates}
    })()`)
  }
  async function requireVideoLayout(rows,locale,width,label){
    await waitVideoRows(rows)
    const result=await videoLayout(rows,locale,width)
    assert(!result.missing&&!result.failures.length,label+' '+JSON.stringify(result))
  }
  const activeVideos=videoRows.filter(row=>row.billing_state==='held')
  const firstVideoPage=videoRows.slice(0,20)
  const secondVideoPage=videoRows.slice(20)
  // A returning administrator has already completed the existing onboarding
  // tour. Its delayed pointer-blocking overlay is unrelated to video history;
  // use the real persisted completion state for this isolated route fixture.
  await evaluate('localStorage.setItem("sub2api_locale","en");localStorage.setItem("admin_guide_1_admin_v4_interactive","true")')
  await navigate('/my-videos',videoPage)
  await waitVideoRows(activeVideos)
  assert(videoListCalls.at(-1).view==='active'&&!videoListCalls.at(-1).after,'initial video view must query current held tasks')
  assert(await evaluate(`!document.querySelector(${JSON.stringify(videoTest('video-download'))})&&!!document.querySelector(${JSON.stringify(videoTest('videos-updated'))})`),'active view must show snapshot time and no download')
  await pointerClick(videoTest('videos-all'))
  await waitVideoRows(firstVideoPage)
  assert(videoListCalls.at(-1).view==='all'&&!videoListCalls.at(-1).after,'all-history request must start at first page')
  let userMatrices=0
  for(const zoom of [1,1.25])for(const physical of widths){
    const width=Math.floor(physical/zoom)
    await send('Emulation.setDeviceMetricsOverride',{width,height:Math.floor(1100/zoom),deviceScaleFactor:zoom,mobile:false})
    await until(()=>evaluate(`innerWidth===${width}&&!!document.querySelector(${JSON.stringify(videoData+' table')})===${width>=768}`),'my videos responsive switch '+physical+'/'+zoom)
    await sleep(350)
    await requireVideoLayout(firstVideoPage,'en',width,'my videos layout '+physical+'/'+zoom)
    console.log('PASS layout my videos',physical,zoom===1?'100%':'125%',width,width>=768?'desktop table':'mobile cards')
    userMatrices++
  }
  assert(userMatrices===38,'my videos matrix '+userMatrices+'/38')
  // Last matrix entry is 320/125%, i.e. only 256 CSS pixels. Actually
  // operate the visible mobile controls, verify the network cursor, and
  // download the second page's video to the isolated Chrome profile.
  assert(await evaluate('innerWidth')===256,'smallest mobile width not reached')
  await send('Page.setDownloadBehavior',{behavior:'allow',downloadPath:profile})
  async function downloadVideoFile(row){
    const before=videoDownloadCalls.length
    await pointerClick(videoRowTest(row,'video-download'))
    await until(()=>videoDownloadCalls.length===before+1,'download request did not reach fixture')
    assert(videoDownloadCalls.at(-1)===row.id,'wrong video downloaded')
    const filename=join(profile,row.id+'.mp4')
    await until(async()=>{try{return (await readFile(filename)).equals(videoBytes)}catch{return false}},'Chrome did not save expected MP4 '+row.id)
  }
  async function forwardVideoPage(){
    await pointerClick(videoTest('videos-next'))
    await waitVideoRows(secondVideoPage)
    assert(videoListCalls.at(-1).after===firstVideoPage.at(-1).id&&videoListCalls.at(-1).view==='all','next page did not request returned cursor')
    assert(await evaluate(`document.querySelector(${JSON.stringify(videoTest('videos-next'))}).disabled`),'last page must not advertise a further page')
  }
  async function backVideoPage(){
    await pointerClick(videoTest('videos-prev'))
    await waitVideoRows(firstVideoPage)
    assert(!videoListCalls.at(-1).after&&videoListCalls.at(-1).view==='all','previous page did not restore first page')
    assert(await evaluate(`document.querySelector(${JSON.stringify(videoTest('videos-prev'))}).disabled`),'first page must not have previous page')
  }
  await forwardVideoPage()
  await requireVideoLayout(secondVideoPage,'en',256,'mobile second page')
  await downloadVideoFile(secondVideoPage[0])
  await backVideoPage()
  await pointerClick(videoRowTest(firstVideoPage[0],'video-row-key'))
  await waitVideoRows([firstVideoPage[0]])
  assert(videoListCalls.at(-1).api_key_id===historicKeyID&&!videoListCalls.at(-1).after,'historical Key click must preserve exact decimal ID and reset cursor')
  await requireVideoLayout([firstVideoPage[0]],'en',256,'mobile historical Key filtering')
  console.log('PASS my videos 256 CSS px: pointer-accessible history pagination, exact deleted Key filter and saved MP4 bytes')

  await send('Emulation.setDeviceMetricsOverride',{width:1440,height:1100,deviceScaleFactor:1,mobile:false})
  await evaluate('localStorage.setItem("sub2api_locale","zh")')
  await send('Page.reload')
  await waitVideoRows(activeVideos)
  await pointerClick(videoTest('videos-all'))
  await requireVideoLayout(firstVideoPage,'zh',1440,'Chinese desktop video history')
  await forwardVideoPage()
  await requireVideoLayout(secondVideoPage,'zh',1440,'Chinese desktop second video page')
  await backVideoPage()
  await downloadVideoFile(firstVideoPage[6])
  await send('Emulation.setDeviceMetricsOverride',{width:256,height:880,deviceScaleFactor:1.25,mobile:false})
  await sleep(350)
  await requireVideoLayout(firstVideoPage,'zh',256,'Chinese minimum-width video history')
  assert(videoDownloadCalls.length===2,'video history must not download automatically')
  console.log('PASS real My Videos route: all stages and exact billing in English / Chinese, valid long IDs and Key names, real cursor paging, desktop and mobile Blob downloads; matrix '+userMatrices+'/38')
  const pendingVideo=videoRows[9]
  await pointerClick(videoRowTest(pendingVideo,'video-download'))
  await until(()=>rowText(videoTest('videos-download-error'),'视频已超过7天保留期。'),'authoritative 410 safe message missing')
  assert(!(await evaluate('!!document.querySelector('+JSON.stringify(videoRowTest(pendingVideo,'video-download'))+')')),'410 did not disable the expired video')
  assert(await rowText(videoRowTest(pendingVideo,'video-retention'),'已超过7天保留期'),'410 expiry row state missing')
  // Limit the fixture to completed-only rows via its existing exact task
  // filter. A near deadline must expire locally without making another GET.
  const expiring=videoRows[8]
  expiring.retention_state='stored';expiring.retention_expires_at=snapshotTime+2
  await setInput(videoTest('videos-task-id'),expiring.id)
  await pointerClick(videoTest('videos-filter'))
  await waitVideoRows([expiring])
  const expiryLists=videoListCalls.length
  await until(()=>rowText(videoRowTest(expiring,'video-retention'),'已超过7天保留期'),'local deadline did not expire')
  assert(!(await evaluate('!!document.querySelector('+JSON.stringify(videoRowTest(expiring,'video-download'))+')')),'expired local download still visible')
  assert(videoListCalls.length===expiryLists&&videoDownloadCalls.length===3,'local expiry made an unexpected network request')
  console.log('PASS video retention: stored download, pending/failed and expired states, authoritative 410, local completed-only expiry without refresh')
  const userTasksBeforeSpecs=videoListCalls.length
  await pointerClick('[data-testid="video-models-tab"]')
  await until(()=>rowText('[data-testid="video-specs-table"]','Fixture edited recommendation'),'user did not see shared saved note')
  assert(await rowText('[data-testid="video-specs-table"]','¥0.53'),'user selling price missing')
  assert(await evaluate(`(()=>{
    const quotes=[...document.querySelectorAll('[data-testid="video-specs-table"] .vm-official')];
    return quotes.length===2&&quotes[0].textContent.includes('¥1.06')&&!!quotes[0].querySelector('.vm-official-fold')&&
      quotes[1].textContent.includes('¥1.10')&&!quotes[1].querySelector('.vm-official-fold');
  })()`),'official price and stale discount projection missing')
  assert(videoListCalls.length===userTasksBeforeSpecs,'opening user specifications requested tasks')
  const assertCustomerSpecs=async label=>{
   for(const forbidden of ['Cost','Margin','Margin warning line','Manage','To review','成本','利润','预警线','管理','待处理'])assert(!(await rowText('[data-testid="video-model-specs"]',forbidden)),label+' leaked '+forbidden)
   assert(await evaluate('!document.querySelector("[data-testid=video-model-specs] .vm-tabs,[data-testid=video-model-specs] .vm-stats,[data-testid=video-model-specs] .vm-model-side")'),label+' management controls leaked')
   for(const width of [1920,1440,1024,768,390]){
    await send('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false})
    await sleep(150)
    assert(await evaluate('document.documentElement.scrollWidth<=innerWidth+2'),label+' page overflow '+width)
    assert(await evaluate('(()=>{const x=document.querySelector("[data-testid=video-model-specs] .vm-tablewrap");return x.scrollWidth<=x.clientWidth+2})()'),label+' table overflow '+width)
    if(width===1920||width===390)assert(await evaluate(`(()=>{
      const quote=document.querySelector('[data-testid="video-specs-table"] .vm-quote');
      const site=quote.querySelector('.vm-amt').getBoundingClientRect(),other=quote.querySelector('.vm-official').getBoundingClientRect();
      const official=quote.querySelector('.vm-official s').getBoundingClientRect(),fold=quote.querySelector('.vm-official-fold').getBoundingClientRect();
      const pair=official.right<=fold.left&&official.top<fold.bottom&&fold.top<official.bottom;
      return pair&&(${width}===1920?site.right<=other.left&&site.top<other.bottom:site.bottom<=other.top+1);
    })()`),label+' official price and discount layout '+width)
   }
  }
  await assertCustomerSpecs('A11 customer')
  await evaluate("document.documentElement.classList.remove('dark')")
  await specsAppearance(false,false)
  await evaluate("document.documentElement.classList.add('dark')")
  await specsAppearance(true,false)
  await evaluate("document.documentElement.classList.remove('dark')")
  console.log('PASS user independent specifications, same model and selling price')



  // Simple-mode existing mixed account: capability/specification projection
  // cannot be sent as a replacement when another allowed field is saved.
  const beforeSimpleQuoteReads=quoteReads
  const beforeSimpleDetailQuoteReads=detailQuoteReads
  fixtureUser={...user,run_mode:'simple',username:'Fixture simple admin'}
  await send('Emulation.setDeviceMetricsOverride',{width:1440,height:1100,deviceScaleFactor:1,mobile:false})
  await navigate('/admin/accounts','[data-testid="account-edit"]')
  await until(()=>evaluate(`JSON.parse(localStorage.getItem('auth_user')||'null')?.username==='Fixture simple admin'`),'simple admin auth state did not refresh')
  await pointerClick('[data-testid="account-edit"]')
  await until(()=>evaluate(`document.querySelector(${JSON.stringify(endpoint('videos'))})?.disabled===true`),'simple mixed capability control must be disabled')
  assert(await evaluate(`document.querySelector(${JSON.stringify(endpoint('audio_speech'))})?.disabled===true&&document.querySelector(${JSON.stringify(endpoint('audio_speech'))})?.checked===true`),'simple mixed speech configuration must remain protected')
  assert(await evaluate(`!document.querySelector('[data-testid="video-settings-specification"]')`),'simple mixed account must not edit projected specifications')
  assert(quoteReads===beforeSimpleQuoteReads&&detailQuoteReads===beforeSimpleDetailQuoteReads,'simple mode must not fetch classification quotes')
  const beforeSimpleSave=changes.filter(x=>x.kind==='account').length
  await pointerClick('button[form="edit-account-form"][type="submit"]')
  await until(()=>changes.filter(x=>x.kind==='account').length===beforeSimpleSave+1,'simple-mode unrelated account edit did not save')
  const simpleCredentials=changes.filter(x=>x.kind==='account').at(-1).input.credentials
  assert(!Object.hasOwn(simpleCredentials,'openai_capabilities')&&!Object.hasOwn(simpleCredentials,'openai_videos'),'simple projection was submitted as a replacement')
  console.log('PASS simple mixed capability/specification protection on original edit save')

  // Representatives only, not a second viewport matrix. These are real
  // SPA navigation checks in the isolated fixture, NOT server-side JWT or
  // ownership evidence (those belong to the PostgreSQL integration tests).
  Object.assign(settings,{backend_mode_enabled:false,payment_enabled:true,subscription_enabled:true,available_channels_enabled:true,affiliate_enabled:true})
  const retiredGuideDraft=JSON.stringify({schemaVersion:1,modules:[{id:'keys',enabled:true},{id:'quick-start',enabled:true,menuId:'draft-target'}]})
  const simpleHidden=['/batch-image','/usage','/subscriptions','/purchase','/orders','/redeem','/affiliate']
  const standardEntries=[...simpleHidden,'/available-channels']
  const navLink=path=>`aside nav > .sidebar-section > a[href="${path}"]`
  async function ordinaryNavPaths(){
    return evaluate(`(()=>[...document.querySelectorAll('aside nav > .sidebar-section > a')].filter(e=>{const r=e.getBoundingClientRect(),s=getComputedStyle(e);return r.width>0&&r.height>0&&s.display!=='none'&&s.visibility!=='hidden'}).map(e=>e.getAttribute('href')))()`)
  }
  for(const mode of ['standard','simple']){
    await send('Emulation.setDeviceMetricsOverride',{width:1440,height:1100,deviceScaleFactor:1,mobile:false})
    await send('Page.navigate',{url:'about:blank'})
    await until(()=>evaluate('location.href==="about:blank"'),'previous fixture document not unloaded')
    await send('Storage.clearDataForOrigin',{origin:base,storageTypes:'all'})
    fixtureUser={...user,id:mode==='standard'?2:3,email:`${mode}@example.invalid`,username:`Fixture ${mode} refreshed`,role:'user',run_mode:mode}
    fixtureSession='fixture.'+Buffer.from(JSON.stringify({user_id:fixtureUser.id,sid:'ordinary-'+mode})).toString('base64url')+'.synthetic'
    const cachedUser={...fixtureUser,username:`Fixture ${mode} bootstrap`}
    let releaseMe
    // Before delivering the simple-mode response, prove the identical
    // Gemini eligibility actually makes Batch Images visible in standard
    // mode. Then let the real auth/me refresh apply simple mode.
    if(mode==='simple')fixtureMeGate=new Promise(resolve=>{releaseMe=resolve})
    const script=await send('Page.addScriptToEvaluateOnNewDocument',{source:'if(location.origin==='+JSON.stringify(base)+'){localStorage.setItem("auth_token",'+JSON.stringify(fixtureSession)+');localStorage.setItem("auth_user",'+JSON.stringify(JSON.stringify(cachedUser))+');localStorage.setItem("sub2api_locale","en");localStorage.setItem("theme","light");localStorage.setItem("s2o:configuration-preview:v1",'+JSON.stringify(retiredGuideDraft)+');}'})
    try{
      await navigate('/keys?onboarding-preview=1','[data-tour="key-name"]')
      assert(await evaluate('location.pathname==="/keys"&&document.querySelector(\'[data-tour="key-name"]\')?.textContent.includes("Fixture Gemini Key")'),'ordinary user did not actually open Keys')
      await until(()=>fixtureMeCalls.includes(fixtureUser.id)&&fixtureKeyCalls.some(call=>call.userID===fixtureUser.id&&call.page_size==='100'&&call.status==='active'),'ordinary user auth/me and batch-image access did not execute')
      await until(async()=>{
        const paths=await ordinaryNavPaths()
        return standardEntries.every(path=>paths.includes(path))
      },'fixture did not expose the original standard-mode entries, including eligible Batch Images')
      releaseMe?.()
      fixtureMeGate=undefined
      // refreshUser applies the mode before persisting the response (without
      // run_mode); the changed username cannot come from the bootstrap cache.
      await until(()=>evaluate(`(()=>{const current=JSON.parse(localStorage.getItem('auth_user')||'null');return current?.id===${fixtureUser.id}&&current?.username===${JSON.stringify(fixtureUser.username)}&&current?.role==='user'&&!Object.hasOwn(current,'run_mode')})()`),'ordinary user auth/me was not applied')
      if(mode==='simple')await until(async()=>{
        const paths=await ordinaryNavPaths()
        return simpleHidden.every(path=>!paths.includes(path))&&paths.includes('/available-channels')
      },'simple mode did not apply channel visibility and standard-only links after auth/me')
      assert(await evaluate('!document.querySelector("#s2o-launcher,#s2o-continuation,#s2o-replay-picker,[data-s2o-step]")'),'old preview draft restored the retired ordinary user guide')
      const paths=await ordinaryNavPaths()
      assert(paths.includes('/keys')&&paths.includes('/my-videos')&&!paths.some(path=>path.startsWith('/admin/')),'ordinary user needs a top-level My Videos link, not an admin menu')
      assert(await rowText(navLink('/my-videos'),'My Videos'),'ordinary user navigation label is missing')
      if(mode==='standard')assert(paths.indexOf('/batch-image')<paths.indexOf('/my-videos')&&paths.indexOf('/my-videos')<paths.indexOf('/usage')&&standardEntries.every(path=>paths.includes(path)),'standard sidebar My Videos order')
      else assert(simpleHidden.every(path=>!paths.includes(path))&&paths.includes('/available-channels'),'simple sidebar did not preserve channel visibility and hidden entries')
      await pointerClick(navLink('/my-videos'))
      await until(()=>evaluate('location.pathname==="/my-videos"'),'ordinary user sidebar click did not navigate to My Videos')
      await requireVideoLayout(activeVideos,'en',1440,'ordinary '+mode+' My Videos destination')
      assert(await evaluate(`document.querySelector(${JSON.stringify(navLink('/my-videos'))})?.classList.contains('sidebar-link-active')`),'ordinary user destination link is not active')
      if(mode==='simple'){
        const destinationPaths=await ordinaryNavPaths()
        assert(simpleHidden.every(path=>!destinationPaths.includes(path))&&destinationPaths.includes('/available-channels'),'simple-mode navigation did not preserve the enabled channel link and hidden entries')
        assert(await evaluate('!document.querySelector("[data-testid=video-models-tab]")'),'simple mode must not show the specifications tab')
      }else{
        const before=videoListCalls.length
        await pointerClick('[data-testid="video-models-tab"]')
        await until(()=>rowText('[data-testid="video-specs-table"]','Fixture edited recommendation'),'ordinary user cannot see the same model note')
        assert(videoListCalls.length===before,'opening ordinary user specs requested old tasks')
        await assertCustomerSpecs('A11 ordinary customer')
        const previousMenus=settings.custom_menu_items
        const menu=id=>({id,label:'Fixture '+id,url:'https://canvas.usegoodai.com/',icon_svg:'',visibility:'user',sort_order:0})
        try{
          settings.custom_menu_items=[menu('onboarding-quick-start')]
          await navigate('/custom/onboarding-quick-start?onboarding-preview=1','.s2o-quick-start')
          assert(await evaluate('!document.querySelector(".header-canvas-link,.canvas-page-layout,.canvas-status-trigger,.custom-page-layout iframe")&&!!document.querySelector("#windows-command")'),'built-in article was incorrectly classified as Canvas')
          settings.custom_menu_items=[menu('draft-target')]
          await navigate('/custom/draft-target?onboarding-preview=1','.canvas-page-layout iframe')
          assert(await evaluate('!!document.querySelector(".header-canvas-link")&&!document.querySelector(".s2o-quick-start")'),'ordinary Canvas menu was replaced by the old preview article binding')
          console.log('PASS real pages ignore retired preview bindings; built-in article and Canvas entries remain distinct')
        }finally{settings.custom_menu_items=previousMenus}
      }
      console.log('PASS isolated ordinary user sidebar',mode,'actual top-level Keys -> My Videos navigation; auth/me applied; old visibility and order preserved')
    }finally{
      releaseMe?.()
      fixtureMeGate=undefined
      await send('Page.removeScriptToEvaluateOnNewDocument',{identifier:script.identifier})
    }
  }
  }
} catch(error) {
  dashboardEvidence.error=String(error)
  throw error
} finally {
  ws?.close()
  chrome.kill('SIGTERM')
  server.close()
  await sleep(200)
  await rm(profile,{recursive:true,force:true})
  await writeFile(join(dashboardEvidenceDir,'result.json'),JSON.stringify(dashboardEvidence,null,2))
}
