import type {ParamMap} from '@angular/router';

export function positiveParam(params: ParamMap, name: string): string | undefined {
  const values = params.getAll(name);
  const value = values[0];
  return values.length === 1 && value && /^[1-9]\d*$/u.test(value) && Number.isSafeInteger(Number(value))
    ? value
    : undefined;
}
