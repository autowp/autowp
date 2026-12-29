// Repeated URL parameters arrive as arrays; absent parameters arrive as undefined.
export type RouteParam = string | string[] | undefined;

export function validID(id: string) {
  return /^[1-9]\d{0,18}$/u.test(id) && BigInt(id) <= 9223372036854775807n;
}

export function optionalId(value: null | string): string | undefined {
  return value === null || value === '' ? undefined : value;
}

export function pageNumber(value: null | RouteParam): number {
  const page = Array.isArray(value) && value.length === 1 ? value[0] : value;
  return typeof page === 'string' && /^[1-9]\d{0,9}$/u.test(page) && Number(page) <= 2147483647 ? Number(page) : 1;
}

export function enumParam<T extends string>(values: Record<T, T>, value: null | RouteParam, fallback: NoInfer<T>): T {
  return typeof value === 'string' && Object.hasOwn(values, value) ? values[value as T] : fallback;
}
