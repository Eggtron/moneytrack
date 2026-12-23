import { Check, ChevronDown, X } from 'lucide-react'
import { Dialog, DropdownMenu } from 'radix-ui'
import { createContext, useCallback, useContext, useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from 'react'

// ---- toast ----

interface ToastMsg { text: string; error?: boolean; action?: { label: string; run: () => void } }
const ToastContext = createContext<(t: ToastMsg) => void>(() => {})
export const useToast = () => useContext(ToastContext)

export function ToastProvider({ children }: { children: ReactNode }) {
  const [msg, setMsg] = useState<ToastMsg | null>(null)
  const timer = useRef(0)
  const show = useCallback((t: ToastMsg) => {
    clearTimeout(timer.current)
    setMsg(t)
    timer.current = window.setTimeout(() => setMsg(null), t.action || t.error ? 8000 : 3500)
  }, [])
  return (
    <ToastContext value={show}>
      {children}
      <div className="toast-area" role="status">
        {msg && (
          <div className={'toast' + (msg.error ? ' toast-error' : '')}>
            <span>{msg.text}</span>
            {msg.action && (
              <button type="button" onClick={() => { setMsg(null); msg.action!.run() }}>
                {msg.action.label}
              </button>
            )}
          </div>
        )}
      </div>
    </ToastContext>
  )
}

/** Reports the outcome of an action as a toast. */
export function useReport() {
  const toast = useToast()
  return async (p: Promise<unknown>, done?: string) => {
    try {
      await p
      if (done) toast({ text: done })
      return true
    } catch (e) {
      toast({ text: (e as Error).message, error: true })
      return false
    }
  }
}

// ---- sheet: from the bottom on phones, centred on tablets, a side panel on desktops ----

export function Sheet({ title, small, onClose, menu, children, footer, onSubmit }: {
  title: string
  small?: boolean // a short question: stays a centred dialog on large screens
  onClose: () => void
  menu?: ReactNode
  children: ReactNode
  footer?: ReactNode
  onSubmit?: () => void
}) {
  const submit = (e: FormEvent) => {
    e.preventDefault()
    onSubmit?.()
  }
  return (
    <Dialog.Root open onOpenChange={(open) => !open && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className="overlay" />
        <Dialog.Content
          className={small ? 'sheet sheet-small' : 'sheet'}
          aria-describedby={undefined}
          // Toast buttons live outside the dialog and must not close it.
          onInteractOutside={(e) => (e.target as Element).closest('.toast-area') && e.preventDefault()}
        >
          <header className="sheet-head">
            <Dialog.Title>{title}</Dialog.Title>
            {menu}
            <Dialog.Close className="icon-btn" aria-label="Schließen">
              <X size={20} />
            </Dialog.Close>
          </header>
          <form className="sheet-form" onSubmit={submit} noValidate>
            <div className="sheet-body">{children}</div>
            {footer && <footer className="sheet-foot">{footer}</footer>}
          </form>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  )
}

export function Confirm({ title, text, action, danger, onConfirm, onClose }: {
  title: string
  text: ReactNode
  action: string
  danger?: boolean
  onConfirm: () => void
  onClose: () => void
}) {
  return (
    <Sheet
      small
      title={title}
      onClose={onClose}
      onSubmit={onConfirm}
      footer={<button className={'btn ' + (danger ? 'btn-danger' : 'btn-primary')}>{action}</button>}
    >
      <p>{text}</p>
    </Sheet>
  )
}

/**
 * A column that stays in view while the one next to it scrolls. If it is taller
 * than the window, it scrolls along until its end is visible and stays there.
 */
export function StickyColumn({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const el = ref.current!
    const ro = new ResizeObserver(() => el.style.setProperty('--height', `${el.offsetHeight}px`))
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  return <div className="sticky-col" ref={ref}>{children}</div>
}

// ---- menus ----

export type MenuItem =
  | { label: string; icon?: ReactNode; danger?: boolean; checked?: boolean; run: () => void }
  | { heading: string }
  | 'line'
  | false
  | null
  | undefined

export function Menu({ trigger, items, label, className = 'icon-btn', align = 'end' }: {
  trigger: ReactNode
  items: MenuItem[]
  label?: string
  className?: string
  align?: 'start' | 'center' | 'end'
}) {
  return (
    <DropdownMenu.Root>
      <DropdownMenu.Trigger className={className} aria-label={label} type="button">
        {trigger}
      </DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content className="menu" align={align} sideOffset={6} collisionPadding={12}>
          {items.map((it, i) => {
            if (!it) return null
            if (it === 'line') return <DropdownMenu.Separator key={i} className="menu-line" />
            if ('heading' in it) return <DropdownMenu.Label key={i} className="menu-heading">{it.heading}</DropdownMenu.Label>
            const inner = (
              <>
                {it.icon}
                <span>{it.label}</span>
                {it.checked && <Check size={16} className="menu-check" />}
              </>
            )
            const cls = 'menu-item' + (it.danger ? ' danger' : '')
            return it.checked === undefined ? (
              <DropdownMenu.Item key={i} className={cls} onSelect={it.run}>{inner}</DropdownMenu.Item>
            ) : (
              <DropdownMenu.CheckboxItem key={i} className={cls} checked={it.checked} onSelect={it.run}>{inner}</DropdownMenu.CheckboxItem>
            )
          })}
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  )
}

/** Dropdown that shows the current choice, e.g. a filter. */
export function Picker<T extends string | number>({ value, options, onChange, label, align }: {
  value: T
  options: [T, string][]
  onChange: (v: T) => void
  label: string
  align?: 'start' | 'end'
}) {
  const current = options.find((o) => o[0] === value)?.[1]
  return (
    <Menu
      className="picker"
      align={align}
      label={`${label}: ${current}`}
      trigger={<><span>{current}</span><ChevronDown size={16} /></>}
      items={[{ heading: label }, ...options.map(([v, text]) => ({ label: text, checked: v === value, run: () => onChange(v) }))]}
    />
  )
}

// ---- form fields ----

export function Field({ label, hint, children }: { label: string; hint?: ReactNode; children: (id: string) => ReactNode }) {
  const id = useId()
  return (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      {children(id)}
      {hint && <small>{hint}</small>}
    </div>
  )
}

export function TextField({ label, hint, value, onChange, ...rest }: {
  label: string
  hint?: ReactNode
  value: string
  onChange: (v: string) => void
} & Omit<React.ComponentProps<'input'>, 'value' | 'onChange'>) {
  return (
    <Field label={label} hint={hint}>
      {(id) => <input id={id} value={value} onChange={(e) => onChange(e.target.value)} {...rest} />}
    </Field>
  )
}

export function SelectField({ label, hint, value, onChange, options }: {
  label: string
  hint?: ReactNode
  value: string | number
  onChange: (v: string) => void
  options: [string | number, string][]
}) {
  return (
    <Field label={label} hint={hint}>
      {(id) => (
        <select id={id} value={value} onChange={(e) => onChange(e.target.value)}>
          {options.map(([v, text]) => <option key={v} value={v}>{text}</option>)}
        </select>
      )}
    </Field>
  )
}

export function Switch({ label, hint, checked, onChange, disabled }: {
  label: string
  hint?: ReactNode
  checked: boolean
  onChange: (v: boolean) => void
  disabled?: boolean
}) {
  return (
    <label className="switch-row">
      <span>
        {label}
        {hint && <small>{hint}</small>}
      </span>
      <input type="checkbox" role="switch" className="switch" checked={checked} disabled={disabled} onChange={(e) => onChange(e.target.checked)} />
    </label>
  )
}

export function Segmented<T extends string>({ label, value, onChange, options }: {
  label: string
  value: T
  onChange: (v: T) => void
  options: [T, string][]
}) {
  const name = useId()
  return (
    <fieldset className="segmented">
      <legend className="sr-only">{label}</legend>
      {options.map(([v, text]) => (
        <label key={v}>
          <input type="radio" name={name} checked={v === value} onChange={() => onChange(v)} />
          <span>{text}</span>
        </label>
      ))}
    </fieldset>
  )
}

export const Empty = ({ title, children }: { title: string; children?: ReactNode }) => (
  <div className="empty">
    <strong>{title}</strong>
    {children && <p>{children}</p>}
  </div>
)

export const LoadError = ({ error, retry }: { error: Error; retry: () => void }) => (
  <Empty title="Das konnte nicht geladen werden">
    {error.message}
    <br />
    <button type="button" className="link" onClick={retry}>Noch einmal versuchen</button>
  </Empty>
)
