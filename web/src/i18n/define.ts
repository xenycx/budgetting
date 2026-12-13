// Each feature namespace lives in its own file under ./ns and is owned by one
// agent. defineNs forces the en dictionary to have exactly ka's shape.
export type Widen<T> = T extends string
  ? string
  : T extends (...args: infer A) => string
    ? (...args: A) => string
    : T extends readonly (infer U)[]
      ? readonly Widen<U>[]
      : { [K in keyof T]: Widen<T[K]> }

export function defineNs<T>(ka: T, en: Widen<T>): { ka: T; en: Widen<T> } {
  return { ka, en }
}
