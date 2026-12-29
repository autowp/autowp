import type {Code} from '@grpc/models';
import type {Observable} from 'rxjs';

import {HttpErrorResponse, HttpStatusCode} from '@angular/common/http';
import {throwError} from 'rxjs';

export const notFoundError = (): Observable<never> =>
  throwError(() => new HttpErrorResponse({status: HttpStatusCode.NotFound, error: {message: 'Not found'}}));

export function hasJsonStatus(error: unknown, ...codes: Code[]): boolean {
  if (!(error instanceof HttpErrorResponse)) return false;
  const body: unknown = error.error;
  const statusCodes: readonly number[] = codes;
  return (
    !!body &&
    typeof body === 'object' &&
    'code' in body &&
    typeof body.code === 'number' &&
    statusCodes.includes(body.code)
  );
}

// rxResource can wrap the original HTTP failure in Error.cause.
function httpError(error: unknown): HttpErrorResponse | undefined {
  if (error instanceof HttpErrorResponse) return error;
  return error instanceof Error && error.cause instanceof HttpErrorResponse ? error.cause : undefined;
}

export const isNotFoundError = (error: unknown): boolean => httpError(error)?.status === HttpStatusCode.NotFound;

export const errorMessage = (error: unknown): string => {
  const response = httpError(error);
  if (response) {
    const body: unknown = response.error;
    if (body && typeof body === 'object' && 'message' in body && typeof body.message === 'string') {
      return body.message;
    }
    return response.message;
  }
  if (error instanceof Error) return error.message;
  return typeof error === 'string' ? error : $localize`Unknown error`;
};
