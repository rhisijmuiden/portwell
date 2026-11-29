// Live presence: who is in which folder, over FTP, SFTP, SCP, WebDAV or the
// web. One Server-Sent Events stream per file manager, plus a heartbeat that
// tells the server which folder this browser shows.
import { useEffect, useMemo, useRef, useState } from 'react'
import { api, type PresenceConn } from './api'

export function usePresence(path: string, myUserId?: string) {
  const [conns, setConns] = useState<Map<string, PresenceConn>>(new Map())
  const [selfId, setSelfId] = useState<string>()
  const [live, setLive] = useState(false)
  const pathRef = useRef(path)
  pathRef.current = path

  useEffect(() => {
    const es = new EventSource('/api/v1/presence/stream', { withCredentials: true })
    es.addEventListener('open', () => setLive(true))
    es.addEventListener('error', () => setLive(false))
    es.addEventListener('snapshot', (e) => {
      const list = JSON.parse((e as MessageEvent).data) as PresenceConn[]
      setConns(new Map(list.map((c) => [c.id, c])))
    })
    const upsert = (e: Event) => {
      const { conn } = JSON.parse((e as MessageEvent).data) as { conn: PresenceConn }
      setConns((m) => new Map(m).set(conn.id, conn))
    }
    es.addEventListener('join', upsert)
    es.addEventListener('move', upsert)
    es.addEventListener('leave', (e) => {
      const { conn } = JSON.parse((e as MessageEvent).data) as { conn: PresenceConn }
      setConns((m) => {
        const n = new Map(m)
        n.delete(conn.id)
        return n
      })
    })
    return () => es.close()
  }, [])

  useEffect(() => {
    let stop = false
    const beat = () => api.heartbeat(pathRef.current).then((r) => !stop && r.id && setSelfId(r.id)).catch(() => {})
    beat()
    const id = setInterval(beat, 30_000)
    return () => {
      stop = true
      clearInterval(id)
    }
  }, [path])

  return useMemo(() => {
    const others = [...conns.values()].filter((c) => c.id !== selfId && c.userId !== myUserId && c.path)
    const norm = (p: string) => (p.length > 1 ? p.replace(/\/$/, '') : p)
    const here = others.filter((c) => norm(c.path).toLowerCase() === norm(path).toLowerCase())
    const inside = (folder: string) => {
      const f = norm(folder).toLowerCase()
      return others.filter((c) => {
        const p = norm(c.path).toLowerCase()
        return p === f || p.startsWith(f + '/')
      })
    }
    return { here, inside, live, total: others.length }
  }, [conns, selfId, myUserId, path, live])
}

/** Groups connections per person, so one person with two clients shows once. */
export function byPerson(list: PresenceConn[]) {
  const m = new Map<string, { userId: string; name: string; protocols: string[] }>()
  for (const c of list) {
    const p = m.get(c.userId) ?? { userId: c.userId, name: c.displayName || c.username, protocols: [] }
    if (!p.protocols.includes(c.protocol)) p.protocols.push(c.protocol)
    m.set(c.userId, p)
  }
  return [...m.values()]
}
