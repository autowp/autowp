import type {PathKind, SchemaPath, SchemaPathRules} from '@angular/forms/signals';

import {maxLengthError, validate} from '@angular/forms/signals';

// HTML maxlength and Angular maxLength count UTF-16 units. Go counts Unicode code points.
export function maxCodePoints<K extends PathKind>(
  path: SchemaPath<string, SchemaPathRules.Supported, K>,
  limit: number,
) {
  validate(path, ({value}) => (Array.from(value()).length > limit ? maxLengthError(limit) : undefined));
}
