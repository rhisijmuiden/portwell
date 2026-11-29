import clsx from 'clsx'

/** Portwell mark: a P (port) above a wave (well). See brand/BRAND.md. */
export function LogoMark({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 64 64" className={clsx('shrink-0', className)} aria-hidden>
      <defs>
        <linearGradient id="pw-mark-g" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0" stopColor="#1FB5B3" />
          <stop offset="1" stopColor="#0B5F66" />
        </linearGradient>
      </defs>
      <rect width="64" height="64" rx="15" fill="url(#pw-mark-g)" />
      <path d="M23 44V20h10.5a8.5 8.5 0 0 1 0 17H23" fill="none" stroke="#fff" strokeWidth="5.5" strokeLinecap="round" strokeLinejoin="round" />
      <path d="M13 51.5c3.2-2.6 6.3-2.6 9.5 0s6.3 2.6 9.5 0 6.3-2.6 9.5 0 6.3 2.6 9.5 0" fill="none" stroke="#F7B23B" strokeWidth="3.5" strokeLinecap="round" />
    </svg>
  )
}

export function Wordmark({ className }: { className?: string }) {
  return (
    <span className={clsx('text-[19px] font-semibold tracking-[-0.02em]', className)}>
      port<span className="text-harbor-400">well</span>
    </span>
  )
}
