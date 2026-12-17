import { useState, type ReactNode } from 'react';
import { ChevronDown } from 'lucide-react';
import { cn } from 'cn';
import { prettyBody } from '../lib/format';
import { Highlighted } from './CodeTabs';
import { CopyButton } from './CopyButton';

const METHOD_COLOR: Record<string, string> = {
  GET: 'bg-chart-1/12 text-chart-1',
  POST: 'bg-success/12 text-success',
  PUT: 'bg-warning/12 text-warning',
  PATCH: 'bg-warning/12 text-warning',
  DELETE: 'bg-destructive/12 text-destructive',
};

/** Small monospace pill for an HTTP method (GET, POST, …). */
export function MethodBadge({ method }: { method: string }) {
  const m = method.toUpperCase();
  return (
    <span
      className={cn(
        'inline-flex h-5 shrink-0 items-center rounded-sm px-1.5 font-mono text-[11px] font-medium tracking-wide',
        METHOD_COLOR[m] ?? 'bg-muted text-muted-foreground',
      )}
    >
      {m}
    </span>
  );
}

/** True when a string parses as a JSON object, array, string, number, boolean or null. */
function isJson(text: string): boolean {
  const trimmed = text.trim();
  if (!trimmed) return false;
  const first = trimmed[0];
  if (first !== '{' && first !== '[' && first !== '"') return false;
  try {
    JSON.parse(trimmed);
    return true;
  } catch {
    return false;
  }
}

/**
 * Structured HTTP inspector panel: optional method + URL bar, clean key/value
 * headers (with Workly-added headers separated faintly), and Shiki-highlighted
 * JSON body (or plain text fallback) with a quick copy button.
 */
export function HttpPanel({
  method,
  url,
  headers,
  addedHeaders,
  payload,
  body,
  collapsible = false,
  defaultOpen = true,
  onToggle,
  headerRight,
  emptyLabel = 'No headers or body',
  className,
}: {
  method?: string;
  url?: string;
  headers?: Record<string, string>;
  /** Headers Workly adds on delivery (signatures, IDs), rendered fainter. */
  addedHeaders?: Record<string, string>;
  /** Parsed JSON payload (e.g. Task.payload). */
  payload?: unknown;
  /** Raw text body (e.g. Task.body or Attempt.response_body). */
  body?: string;
  collapsible?: boolean;
  defaultOpen?: boolean;
  onToggle?: (open: boolean) => void;
  headerRight?: ReactNode;
  emptyLabel?: string;
  className?: string;
}) {
  const [open, setOpen] = useState(defaultOpen);
  const toggle = () => {
    const next = !open;
    setOpen(next);
    onToggle?.(next);
  };

  const ownEntries = Object.entries(headers ?? {});
  const ownKeys = new Set(ownEntries.map(([k]) => k.toLowerCase()));
  const extraEntries = Object.entries(addedHeaders ?? {})
    .filter(([k]) => !ownKeys.has(k.toLowerCase()))
    .sort(([a], [b]) => a.localeCompare(b));

  const formattedBody =
    payload !== undefined ? JSON.stringify(payload, null, 2) : body !== undefined ? prettyBody(body) : undefined;
  const bodyIsJson = formattedBody !== undefined && (payload !== undefined || isJson(formattedBody));
  const hasHeaders = ownEntries.length > 0 || extraEntries.length > 0;
  const hasContent = hasHeaders || (formattedBody !== undefined && formattedBody !== '');

  return (
    <div className={cn('overflow-hidden rounded-lg border border-border bg-card', className)}>
      {(method || url || collapsible || headerRight) && (
        <div
          className={cn('flex items-center justify-between gap-3 px-3 py-2 text-xs', open && 'border-b border-border')}
        >
          <div className="flex min-w-0 items-center gap-2">
            {method && <MethodBadge method={method} />}
            {url && (
              <span className="min-w-0 truncate font-mono text-foreground" title={url}>
                {url}
              </span>
            )}
          </div>
          <div className="flex shrink-0 items-center gap-2">
            {headerRight}
            {collapsible && (
              <button
                type="button"
                className="flex cursor-pointer items-center gap-1 rounded-sm px-1.5 py-0.5 text-faint transition-colors hover:bg-muted hover:text-foreground"
                aria-expanded={open}
                onClick={toggle}
              >
                <ChevronDown className={cn('size-3.5 transition-transform duration-150', open && 'rotate-180')} />
                {open ? 'Hide details' : 'Show details'}
              </button>
            )}
          </div>
        </div>
      )}
      {open && (
        <div>
          {!hasContent ? (
            <div className="px-3 py-3 font-mono text-xs text-faint">{emptyLabel}</div>
          ) : (
            <>
              {hasHeaders && (
                <div className={cn('px-3 py-2.5', formattedBody && 'border-b border-border')}>
                  <div className="mb-1.5 text-[11px] font-medium tracking-wide text-faint uppercase">Headers</div>
                  <dl className="grid grid-cols-[minmax(0,auto)_minmax(0,1fr)] gap-x-4 gap-y-1 font-mono text-xs leading-relaxed">
                    {ownEntries.map(([k, v]) => (
                      <HeaderRow key={k} name={k} value={v} />
                    ))}
                    {extraEntries.map(([k, v]) => (
                      <HeaderRow key={k} name={k} value={v} faint />
                    ))}
                  </dl>
                </div>
              )}
              {formattedBody !== undefined && formattedBody !== '' && (
                <div className="relative">
                  <div className="flex items-center justify-between px-3 pt-2">
                    <span className="text-[11px] font-medium tracking-wide text-faint uppercase">
                      {bodyIsJson ? 'JSON body' : 'Body'}
                    </span>
                    <CopyButton text={formattedBody} title="Copy body" />
                  </div>
                  {bodyIsJson ? (
                    <Highlighted code={formattedBody} lang="json" />
                  ) : (
                    <pre className="max-h-96 overflow-auto px-3 pt-1 pb-3 font-mono text-xs leading-relaxed whitespace-pre-wrap wrap-break-word">
                      {formattedBody}
                    </pre>
                  )}
                </div>
              )}
            </>
          )}
        </div>
      )}
    </div>
  );
}

function HeaderRow({ name, value, faint = false }: { name: string; value: string; faint?: boolean }) {
  return (
    <>
      <dt className={cn('truncate', faint ? 'text-faint' : 'text-muted-foreground')} title={name}>
        {name}
      </dt>
      <dd
        className={cn('min-w-0 break-all', faint ? 'text-faint' : 'text-foreground')}
        title={faint ? 'Added by Workly on delivery' : undefined}
      >
        {value}
      </dd>
    </>
  );
}
