import { useCallback, useEffect, useState } from 'react'

export type ThemeChoice = 'light' | 'dark' | 'system'
const KEY = 'portwell.theme'

function apply(choice: ThemeChoice) {
  const root = document.documentElement
  if (choice === 'system') root.removeAttribute('data-theme')
  else root.setAttribute('data-theme', choice)
}

export function initTheme() {
  apply((localStorage.getItem(KEY) as ThemeChoice | null) ?? 'system')
}

export function useTheme() {
  const [theme, setTheme] = useState<ThemeChoice>(() => (localStorage.getItem(KEY) as ThemeChoice | null) ?? 'system')
  useEffect(() => apply(theme), [theme])
  const set = useCallback((t: ThemeChoice) => {
    localStorage.setItem(KEY, t)
    setTheme(t)
  }, [])
  return { theme, setTheme: set }
}
