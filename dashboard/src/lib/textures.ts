/** Shared stops for Workly's signature Autumn Ridge texture and mineral pigment references. */
export type GradientStop = { readonly at: string; readonly hex: string };

export const AUTUMN_RIDGE_STOPS: readonly GradientStop[] = [
  { at: '0%', hex: '#24160F' },
  { at: '25%', hex: '#5D2E1C' },
  { at: '50%', hex: '#A45631' },
  { at: '75%', hex: '#D38D5C' },
  { at: '100%', hex: '#EAC08C' },
];

export type PigmentFamily = {
  readonly name: string;
  readonly kanji: string;
  readonly meaning: string;
  readonly role: string;
  readonly stops: readonly GradientStop[];
};

export const PIGMENTS: readonly PigmentFamily[] = [
  {
    name: 'Sumi',
    kanji: '墨',
    meaning: 'Soot ink',
    role: 'Neutrals & paper',
    stops: [
      { at: '0%', hex: '#222525' },
      { at: '39%', hex: '#51595B' },
      { at: '71%', hex: '#A2A8A4' },
      { at: '100%', hex: '#E5E3D9' },
    ],
  },
  {
    name: 'Kohaku',
    kanji: '琥珀',
    meaning: 'Amber',
    role: 'Warning & warmth',
    stops: [
      { at: '0%', hex: '#C9A080' },
      { at: '25%', hex: '#F4C779' },
      { at: '57%', hex: '#C47B36' },
      { at: '100%', hex: '#57342C' },
    ],
  },
  {
    name: 'Koke',
    kanji: '苔',
    meaning: 'Moss',
    role: 'Success & healthy',
    stops: [
      { at: '0%', hex: '#DDE2B7' },
      { at: '30%', hex: '#AAB771' },
      { at: '68%', hex: '#637549' },
      { at: '100%', hex: '#283C32' },
    ],
  },
  {
    name: 'Ruri',
    kanji: '瑠璃',
    meaning: 'Lapis lazuli',
    role: 'Charts & code',
    stops: [
      { at: '0%', hex: '#19213D' },
      { at: '43%', hex: '#3E60BC' },
      { at: '69%', hex: '#87AEDE' },
      { at: '100%', hex: '#E4E8E4' },
    ],
  },
];
