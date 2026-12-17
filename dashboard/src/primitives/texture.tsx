import { useId, type CSSProperties } from 'react';
import { cn } from 'cn';
import { AUTUMN_RIDGE_STOPS } from '../lib/textures';

export type TextureMask = 'none' | 'fade-bottom' | 'fade-top' | 'fade-edges';

const MASKS: Record<TextureMask, string | undefined> = {
  none: undefined,
  'fade-bottom': 'linear-gradient(to bottom, black 0%, black 30%, transparent 100%)',
  'fade-top': 'linear-gradient(to top, black 0%, black 30%, transparent 100%)',
  'fade-edges': 'radial-gradient(ellipse 85% 80% at 50% 50%, black 20%, transparent 100%)',
};

function maskStyle(mask: TextureMask): CSSProperties {
  const m = MASKS[mask];
  return m ? { maskImage: m, WebkitMaskImage: m } : {};
}

/**
 * Workly's single signature texture: Autumn Ridge (#24160F → #EAC08C) layered
 * with a fine 6px micro-diamond halftone. Pure CSS + inline SVG, edge-masked
 * cleanly into `surface` for brand moments (auth, onboarding, empty headers),
 * never behind dense data tables.
 */
export function AutumnRidge({
  direction = 'vertical',
  mask = 'none',
  cell = 6,
  className,
}: {
  direction?: 'vertical' | 'horizontal';
  mask?: TextureMask;
  cell?: number;
  className?: string;
}) {
  const id = useId();
  const patId = `autumn-ridge-${id}`;
  const gradId = `autumn-fade-${id}`;
  const mid = cell / 2;
  const r = cell * 0.24;
  const diamond = `${mid},${mid - r} ${mid + r},${mid} ${mid},${mid + r} ${mid - r},${mid}`;
  const dir = direction === 'vertical' ? '180deg' : '90deg';
  const gradient = `linear-gradient(${dir}, ${AUTUMN_RIDGE_STOPS.map((s) => `${s.hex} ${s.at}`).join(', ')})`;

  return (
    <div
      aria-hidden="true"
      className={cn('pointer-events-none relative overflow-hidden', className)}
      style={{ backgroundImage: gradient, ...maskStyle(mask) }}
    >
      <svg className="absolute inset-0 size-full" xmlns="http://www.w3.org/2000/svg">
        <defs>
          <pattern id={patId} width={cell} height={cell} patternUnits="userSpaceOnUse">
            <polygon points={diamond} fill="white" fillOpacity="0.22" />
          </pattern>
          <linearGradient
            id={gradId}
            x1="0%"
            y1="0%"
            x2={direction === 'horizontal' ? '100%' : '0%'}
            y2={direction === 'vertical' ? '100%' : '0%'}
          >
            <stop offset="0%" stopColor="white" stopOpacity="0.3" />
            <stop offset="55%" stopColor="white" stopOpacity="0.85" />
            <stop offset="100%" stopColor="white" stopOpacity="1" />
          </linearGradient>
          <mask id={`${patId}-m`}>
            <rect width="100%" height="100%" fill={`url(#${gradId})`} />
          </mask>
        </defs>
        <rect width="100%" height="100%" fill={`url(#${patId})`} mask={`url(#${patId}-m)`} />
      </svg>
    </div>
  );
}
