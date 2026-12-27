import type {InvalidParams} from './invalid-params.pipe';

function record(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null;
}

function array(value: unknown): readonly unknown[] {
  return Array.isArray(value) ? value : [];
}

// grpc-gateway expands google.rpc.BadRequest inside the status body's details array.
export function jsonFieldViolations(body: unknown): InvalidParams {
  const fields = new Map<string, Record<string, string>>();
  for (const detail of array(record(body) && body['details'])) {
    if (!record(detail) || detail['@type'] !== 'type.googleapis.com/google.rpc.BadRequest') continue;
    for (const violation of array(detail['fieldViolations'])) {
      if (!record(violation)) continue;
      const {field, description} = violation;
      if (typeof field === 'string' && typeof description === 'string') {
        fields.set(field, {...fields.get(field), [description]: description});
      }
    }
  }
  return Object.fromEntries(fields);
}
