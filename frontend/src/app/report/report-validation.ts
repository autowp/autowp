import type {InvalidParams} from '@utils/invalid-params.pipe';

import {HttpErrorResponse} from '@angular/common/http';
import {Code as StatusCode} from '@grpc/google/rpc/code.pb';
import {jsonFieldViolations} from '@utils/json-field-violations';

export const reportMessageLimit = 2000;

export function reportFieldErrors(error: unknown): InvalidParams | null {
  if (!(error instanceof HttpErrorResponse)) return null;
  const fields = jsonFieldViolations(error.error);
  return Object.keys(fields).length ? fields : null;
}

export function reportAlreadyHandled(error: unknown): boolean {
  const body: unknown = error instanceof HttpErrorResponse ? error.error : undefined;
  return !!body && typeof body === 'object' && 'code' in body && body.code === StatusCode.FAILED_PRECONDITION;
}
