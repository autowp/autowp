type Scalar = boolean | number | string;
type Leaf = readonly Scalar[] | Scalar;

export interface JsonQuery {
  readonly [key: string]: JsonQuery | Leaf | undefined;
}

function isMessage(value: JsonQuery | Leaf): value is JsonQuery {
  return typeof value === 'object' && !Array.isArray(value);
}

// grpc-gateway reads nested protobuf fields from dotted query keys and repeated fields from repeated keys.
export function jsonQueryParams(query: JsonQuery): Record<string, Leaf> {
  const params: Record<string, Leaf> = {};
  function visit(message: JsonQuery, prefix: string) {
    for (const [field, value] of Object.entries(message)) {
      if (value === undefined) continue;
      const key = prefix + field;
      if (isMessage(value)) visit(value, key + '.');
      else params[key] = value;
    }
  }
  visit(query, '');
  return params;
}
