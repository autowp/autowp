import type {InvalidParams} from '@utils/invalid-params.pipe';

import {HttpErrorResponse} from '@angular/common/http';
import {jsonFieldViolations} from '@utils/json-field-violations';
import {StatusCode} from 'grpc-web-client/statuscode';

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
