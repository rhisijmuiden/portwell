import { describe, expect, it } from 'vitest'
import { defaultConfig, jobState, needsAttention, type RunStatus, type SyncJob } from './sync'

const job = (p: Partial<SyncJob>, last?: RunStatus): SyncJob =>
  ({ held: false, enabled: true, failures: 0, conflicts: 0, config: defaultConfig(true, [], 1), recent: last ? [{ status: last }] : [], ...p }) as SyncJob

describe('job state', () => {
  it('shows the most urgent thing first', () => {
    expect(jobState(job({}))).toBe('new')
    expect(jobState(job({}, 'ok'))).toBe('ok')
    expect(jobState(job({ held: true, enabled: false }, 'failed'))).toBe('held')
    expect(jobState(job({ enabled: false }, 'ok'))).toBe('paused')
    expect(jobState(job({ enabled: false }, 'blocked'))).toBe('blocked')
    expect(jobState(job({ conflicts: 2 }, 'ok'))).toBe('conflicts')
    expect(jobState(job({ active: { waiting: true, preview: false } }, 'failed'))).toBe('waiting')
  })
  it('only asks for attention when the retries are used up', () => {
    expect(jobState(job({ failures: 3 }, 'failed'))).toBe('retrying')
    expect(needsAttention(job({ failures: 3 }, 'failed'))).toBe(false)
    expect(jobState(job({ failures: 4 }, 'failed'))).toBe('failed')
    expect(needsAttention(job({ failures: 4 }, 'failed'))).toBe(true)
  })
})
