/**
 * Admin Scheduled Tests API endpoints
 * Handles scheduled test plan management for account connectivity monitoring
 */

import { apiClient } from '../client'
import type { SessionRequestOptions } from '../client'
import type {
  ScheduledTestPlan,
  ScheduledTestResult,
  CreateScheduledTestPlanRequest,
  ManualWhitelistTestRun,
  WhitelistDraftTarget,
  UpdateScheduledTestPlanRequest
} from '@/types'

/**
 * List all scheduled test plans for an account
 * @param accountId - Account ID
 * @returns List of scheduled test plans
 */
export async function listByAccount(accountId: number): Promise<ScheduledTestPlan[]> {
  const { data } = await apiClient.get<ScheduledTestPlan[]>(
    `/admin/accounts/${accountId}/scheduled-test-plans`
  )
  return data ?? []
}

/**
 * Create a new scheduled test plan
 * @param req - Plan creation request
 * @returns Created plan
 */
export async function create(req: CreateScheduledTestPlanRequest): Promise<ScheduledTestPlan> {
  const { data } = await apiClient.post<ScheduledTestPlan>(
    '/admin/scheduled-test-plans',
    req
  )
  return data
}

/**
 * Update an existing scheduled test plan
 * @param id - Plan ID
 * @param req - Fields to update
 * @returns Updated plan
 */
export async function update(id: number, req: UpdateScheduledTestPlanRequest): Promise<ScheduledTestPlan> {
  const { data } = await apiClient.put<ScheduledTestPlan>(
    `/admin/scheduled-test-plans/${id}`,
    req
  )
  return data
}

/**
 * Delete a scheduled test plan
 * @param id - Plan ID
 */
export async function deletePlan(id: number): Promise<void> {
  await apiClient.delete(`/admin/scheduled-test-plans/${id}`)
}

/**
 * List test results for a plan
 * @param planId - Plan ID
 * @param limit - Optional max number of results to return
 * @returns List of test results
 */
export async function listResults(planId: number, limit?: number): Promise<ScheduledTestResult[]> {
  const { data } = await apiClient.get<ScheduledTestResult[]>(
    `/admin/scheduled-test-plans/${planId}/results`,
    {
      params: limit ? { limit } : undefined
    }
  )
  return data ?? []
}

// One-off backend runs survive closing the editor; the normal plan list does not include them.
export async function getWhitelistRun(accountId: number, options?: SessionRequestOptions): Promise<ManualWhitelistTestRun> {
  const { data } = await apiClient.get<ManualWhitelistTestRun>(`/admin/accounts/${accountId}/whitelist-test-run`, options)
  return data
}

export async function startWhitelistRun(accountId: number, body?: { concurrency: number; retry_run_id?: string }, options?: SessionRequestOptions): Promise<ManualWhitelistTestRun> {
  const { data } = await apiClient.post<ManualWhitelistTestRun>(`/admin/accounts/${accountId}/whitelist-test-run`, body, options)
  return data
}

export async function startDraftWhitelistRun(accountId: number, body: { concurrency: number } & ({ models: WhitelistDraftTarget[] } | { retry_run_id: string }), options?: SessionRequestOptions): Promise<ManualWhitelistTestRun> {
  const { data } = await apiClient.post<ManualWhitelistTestRun>(`/admin/accounts/${accountId}/whitelist-test-run/draft`, body, options)
  return data
}

export async function cancelWhitelistRun(accountId: number, runId: string, options?: SessionRequestOptions): Promise<ManualWhitelistTestRun> {
  const { data } = await apiClient.post<ManualWhitelistTestRun>(`/admin/accounts/${accountId}/whitelist-test-run/cancel`, { run_id: runId }, options)
  return data
}

export const scheduledTestsAPI = {
  getWhitelistRun,
  startWhitelistRun,
  startDraftWhitelistRun,
  cancelWhitelistRun,
  listByAccount,
  create,
  update,
  delete: deletePlan,
  listResults
}

export default scheduledTestsAPI
