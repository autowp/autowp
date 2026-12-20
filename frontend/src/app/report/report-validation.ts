import type {InvalidParams} from '@utils/invalid-params.pipe';

import {GrpcStatusEvent} from '@ngx-grpc/common';

import {extractFieldViolations, fieldViolations2InvalidParams} from '../grpc';

export const reportMessageLimit = 2000;

export function reportFieldErrors(error: unknown): InvalidParams | null {
  if (!(error instanceof GrpcStatusEvent)) {
    return null;
  }

  const violations = extractFieldViolations(error);
  return violations.length > 0 ? fieldViolations2InvalidParams(violations) : null;
}
