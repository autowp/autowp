import type {PathKind, SchemaPath, SchemaPathRules} from '@angular/forms/signals';

import {required, requiredError, validate} from '@angular/forms/signals';

export function requiredText<K extends PathKind>(path: SchemaPath<string, SchemaPathRules.Supported, K>) {
  required(path);
  validate(path, ({value}) => (value() && !value().trim() ? requiredError() : undefined));
}
