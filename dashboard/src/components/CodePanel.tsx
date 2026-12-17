import type { ReactNode } from 'react';
import { cn } from 'cn';
import type { CodeLang } from '../lib/highlight';
import { Highlighted } from './CodeTabs';
import { CopyButton } from './CopyButton';

/** A small window for machine text: bodies, headers, commands. Without children/code, just its title bar. */
export function CodePanel({
  title,
  children,
  code,
  lang,
  copy,
  className,
}: {
  title?: ReactNode;
  children?: ReactNode;
  /** Plain code string to syntax-highlight with Shiki (overrides children when provided). */
  code?: string;
  lang?: CodeLang;
  /** Adds a subtle copy button in the title bar (or top-right corner when untitled). */
  copy?: string | (() => Promise<string>);
  className?: string;
}) {
  const hasBody = code !== undefined || children !== undefined;
  return (
    <div className={cn('relative overflow-hidden rounded-lg border border-border bg-card', className)}>
      {title && (
        <div
          className={cn(
            'flex items-center justify-between gap-2 px-3 py-1.5 text-xs text-muted-foreground',
            hasBody && 'border-b border-border',
          )}
        >
          <div className="min-w-0 flex-1">{title}</div>
          {copy && <CopyButton text={copy} title="Copy" />}
        </div>
      )}
      {!title && copy && hasBody && (
        <div className="absolute top-1.5 right-1.5 z-10">
          <CopyButton text={copy} title="Copy" />
        </div>
      )}
      {code !== undefined && lang ? (
        <Highlighted code={code} lang={lang} />
      ) : hasBody ? (
        <pre className="max-h-96 overflow-auto p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap wrap-break-word">
          {code ?? children}
        </pre>
      ) : null}
    </div>
  );
}
