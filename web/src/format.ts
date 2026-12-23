let currency = 'EUR'
export const setCurrency = (c: string) => (currency = c)

export const money = (cents: number, short = false) =>
  new Intl.NumberFormat('de-DE', {
    style: 'currency',
    currency,
    maximumFractionDigits: short ? 0 : 2,
    minimumFractionDigits: short ? 0 : 2,
  }).format(cents / 100)

export const currencySymbol = () =>
  new Intl.NumberFormat('de-DE', { style: 'currency', currency }).formatToParts(0).find((p) => p.type === 'currency')!.value

export const centsToInput = (cents: number) => (cents / 100).toFixed(2).replace('.', ',')

/** Accepts "1.234,56", "1234.56" and "12,5"; returns null if it is not an amount. */
export function parseMoney(text: string): number | null {
  let s = text.replace(/[\s€$]/g, '')
  if (s.includes(',')) s = s.replaceAll('.', '').replace(',', '.')
  else if (/^\d{1,3}(\.\d{3})+$/.test(s)) s = s.replaceAll('.', '')
  if (!/^\d+(\.\d{0,2})?$/.test(s)) return null
  return Math.round(parseFloat(s) * 100)
}

// Dates are plain calendar days (YYYY-MM-DD), handled in UTC to avoid shifts.
const utc = (d: string) => new Date(d + 'T00:00:00Z')
const fmt = (opts: Intl.DateTimeFormatOptions) => {
  const f = new Intl.DateTimeFormat('de-DE', { timeZone: 'UTC', ...opts })
  return (d: string) => f.format(utc(d))
}
export const dayLong = fmt({ weekday: 'long', day: 'numeric', month: 'long' })
export const dayFull = fmt({ day: 'numeric', month: 'long', year: 'numeric' })
export const dayShort = fmt({ day: '2-digit', month: '2-digit', year: 'numeric' })
const monthFmt = fmt({ month: 'long', year: 'numeric' })
export const monthName = (ym: string) => monthFmt(ym + '-01')
export const monthShort = (m: number) => new Intl.DateTimeFormat('de-DE', { month: 'short', timeZone: 'UTC' }).format(new Date(Date.UTC(2024, m, 1)))
export const stamp = (iso: string) => new Intl.DateTimeFormat('de-DE', { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(iso))

export const localToday = () => new Intl.DateTimeFormat('en-CA').format(new Date())
export const addDays = (d: string, n: number) => new Date(utc(d).getTime() + n * 864e5).toISOString().slice(0, 10)
export const daysUntil = (d: string) => Math.round((utc(d).getTime() - utc(localToday()).getTime()) / 864e5)
export const shiftMonth = (ym: string, n: number) => {
  const [y, m] = ym.split('-').map(Number)
  return new Date(Date.UTC(y, m - 1 + n, 1)).toISOString().slice(0, 7)
}

export function relativeDay(d: string): string {
  const n = daysUntil(d)
  if (n === 0) return 'heute'
  if (n === 1) return 'morgen'
  if (n === -1) return 'gestern'
  if (n < 0) return `seit ${-n} Tagen überfällig`
  return n <= 14 ? `in ${n} Tagen` : dayFull(d)
}

export const intervals: [number, string, string][] = [
  [1, 'Monatlich', 'pro Monat'],
  [3, 'Vierteljährlich', 'pro Quartal'],
  [6, 'Halbjährlich', 'pro Halbjahr'],
  [12, 'Jährlich', 'pro Jahr'],
  [24, 'Alle 2 Jahre', 'alle 2 Jahre'],
]
export const per = (months: number) => intervals.find((i) => i[0] === months)?.[2] ?? `alle ${months} Monate`
export const fileSize = (n: number) =>
  n < 1e6 ? `${Math.max(1, Math.round(n / 1e3))} KB` : `${(n / 1e6).toLocaleString('de-DE', { maximumFractionDigits: 1 })} MB`
