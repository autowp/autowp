export function timestampToDate(value: null | string | undefined): Date | undefined {
  return value ? new Date(value) : undefined;
}
