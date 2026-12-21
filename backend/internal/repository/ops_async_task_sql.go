package repository

// Only the existing, authoritative video refund evidence path can enrich a
// previously recorded task. Other repeated facts are ignored by the same key.
const asyncRank = `COALESCE((ops_error_logs.async_task->>'evidence_rank')::int,0)`
const excludedRank = `COALESCE((EXCLUDED.async_task->>'evidence_rank')::int,0)`
const definitiveAsyncEvidence = `(` + excludedRank + `=2 AND ` + asyncRank + `<2)`
const newerAsyncObservation = `(EXCLUDED.upstream_status_code IS NOT NULL AND (ops_error_logs.upstream_status_code IS NULL OR COALESCE((EXCLUDED.async_task->>'upstream_observed_at_ms')::bigint,0)>COALESCE((ops_error_logs.async_task->>'upstream_observed_at_ms')::bigint,0)))`
const oldTask = `ops_error_logs.async_task`
const incomingTask = `EXCLUDED.async_task`

const asyncTaskConflictSQL = ` ON CONFLICT ((async_task->>'task_id'), (async_task->>'dedupe_key')) WHERE async_task IS NOT NULL DO UPDATE SET
 account_id=CASE WHEN ` + definitiveAsyncEvidence + ` THEN EXCLUDED.account_id ELSE COALESCE(ops_error_logs.account_id,EXCLUDED.account_id) END,
 upstream_model=CASE WHEN ` + definitiveAsyncEvidence + ` THEN EXCLUDED.upstream_model ELSE COALESCE(NULLIF(ops_error_logs.upstream_model,''),EXCLUDED.upstream_model) END,
 upstream_endpoint=CASE WHEN ` + definitiveAsyncEvidence + ` THEN EXCLUDED.upstream_endpoint ELSE COALESCE(NULLIF(ops_error_logs.upstream_endpoint,''),EXCLUDED.upstream_endpoint) END,
 error_phase=CASE WHEN ` + definitiveAsyncEvidence + ` THEN EXCLUDED.error_phase ELSE ops_error_logs.error_phase END,
 error_type=CASE WHEN ` + definitiveAsyncEvidence + ` THEN EXCLUDED.error_type ELSE ops_error_logs.error_type END,
 severity=CASE WHEN ` + definitiveAsyncEvidence + ` THEN EXCLUDED.severity ELSE ops_error_logs.severity END,
 error_owner=CASE WHEN ` + definitiveAsyncEvidence + ` THEN EXCLUDED.error_owner ELSE ops_error_logs.error_owner END,
 error_source=CASE WHEN ` + definitiveAsyncEvidence + ` THEN EXCLUDED.error_source ELSE ops_error_logs.error_source END,
 is_business_limited=CASE WHEN ` + definitiveAsyncEvidence + ` THEN EXCLUDED.is_business_limited ELSE ops_error_logs.is_business_limited END,
 status_code=CASE WHEN ` + definitiveAsyncEvidence + ` THEN EXCLUDED.status_code ELSE ops_error_logs.status_code END,
 error_message=CASE WHEN ` + definitiveAsyncEvidence + ` THEN EXCLUDED.error_message ELSE ops_error_logs.error_message END,
 error_body=CASE WHEN ` + definitiveAsyncEvidence + ` THEN EXCLUDED.error_body ELSE ops_error_logs.error_body END,
 upstream_status_code=CASE WHEN ` + definitiveAsyncEvidence + ` OR ` + newerAsyncObservation + ` THEN EXCLUDED.upstream_status_code ELSE ops_error_logs.upstream_status_code END,
 upstream_error_message=CASE WHEN ` + definitiveAsyncEvidence + ` OR ` + newerAsyncObservation + ` THEN EXCLUDED.upstream_error_message ELSE ops_error_logs.upstream_error_message END,
 upstream_error_detail=CASE WHEN ` + definitiveAsyncEvidence + ` OR ` + newerAsyncObservation + ` THEN EXCLUDED.upstream_error_detail ELSE ops_error_logs.upstream_error_detail END,
 upstream_errors=CASE WHEN ` + definitiveAsyncEvidence + ` OR ` + newerAsyncObservation + ` THEN EXCLUDED.upstream_errors ELSE ops_error_logs.upstream_errors END,
 async_task=CASE WHEN ` + definitiveAsyncEvidence + ` THEN ` + incomingTask + ` ELSE ` + oldTask + ` || jsonb_strip_nulls(jsonb_build_object(
  'evidence_rank',GREATEST(` + asyncRank + `,` + excludedRank + `),
  'upstream_task_id',COALESCE(NULLIF(` + oldTask + `->>'upstream_task_id',''),NULLIF(` + incomingTask + `->>'upstream_task_id','')),
  'upstream_request_id',COALESCE(NULLIF(` + oldTask + `->>'upstream_request_id',''),NULLIF(` + incomingTask + `->>'upstream_request_id','')),
  'dispatch',CASE WHEN ` + incomingTask + `->>'dispatch'='sent' THEN 'sent' ELSE ` + oldTask + `->>'dispatch' END,
  'upstream_observed_at_ms',CASE WHEN ` + newerAsyncObservation + ` THEN ` + incomingTask + `->'upstream_observed_at_ms' ELSE ` + oldTask + `->'upstream_observed_at_ms' END,
  'observed_request_id',CASE WHEN ` + newerAsyncObservation + ` THEN COALESCE(` + incomingTask + `->>'observed_request_id','') ELSE ` + oldTask + `->>'observed_request_id' END)) END
 WHERE ` + oldTask + `->>'kind'='video_relay' AND ` + oldTask + `->>'fact'='generation'
 AND ` + incomingTask + `->>'kind'='video_relay' AND ` + incomingTask + `->>'fact'='generation' AND ` + asyncRank + `<2
 AND (` + definitiveAsyncEvidence + ` OR (` + excludedRank + `<2 AND (` + excludedRank + `>` + asyncRank + ` OR
  (NULLIF(` + oldTask + `->>'upstream_task_id','') IS NULL AND NULLIF(` + incomingTask + `->>'upstream_task_id','') IS NOT NULL) OR
  (NULLIF(` + oldTask + `->>'upstream_request_id','') IS NULL AND NULLIF(` + incomingTask + `->>'upstream_request_id','') IS NOT NULL) OR
  (COALESCE(` + oldTask + `->>'dispatch','')<>'sent' AND ` + incomingTask + `->>'dispatch'='sent') OR
  (ops_error_logs.account_id IS NULL AND EXCLUDED.account_id IS NOT NULL) OR
  (NULLIF(ops_error_logs.upstream_model,'') IS NULL AND NULLIF(EXCLUDED.upstream_model,'') IS NOT NULL) OR
  ` + newerAsyncObservation + `)))`
