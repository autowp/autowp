// Repeated URL parameters arrive as arrays; absent parameters arrive as undefined.
export type RouteParam = string | string[] | undefined;

export function validID(id: string) {
  return /^[1-9]\d{0,18}$/u.test(id) && BigInt(id) <= 9223372036854775807n;
}
