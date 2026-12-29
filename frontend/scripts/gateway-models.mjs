// Model the JSON emitted by the gateway. Factories supply defaults for partial drafts.
import {ScalarType} from '@bufbuild/protobuf';

const scalarStrings = new Set([
  ScalarType.FIXED64,
  ScalarType.INT64,
  ScalarType.SFIXED64,
  ScalarType.SINT64,
  ScalarType.STRING,
  ScalarType.UINT64,
]);

function nameOf(desc) {
  if (desc.typeName === 'google.type.Date') return 'CalendarDate';
  if (desc.name === 'ID' && desc.parent) return nameOf(desc.parent) + '.Id';
  return desc.parent ? nameOf(desc.parent) + '.' + desc.name : desc.name;
}

const special = {
  'google.protobuf.Timestamp': 'string',
  'google.protobuf.Int32Value': 'number',
  'google.protobuf.BoolValue': 'boolean',
  'google.protobuf.FieldMask': 'string',
};

function valueType(field) {
  if (field.enum) {
    if (field.enum.typeName === 'google.protobuf.NullValue') return 'null';
    return nameOf(field.enum);
  }
  if (field.message) {
    const known = special[field.message.typeName];
    if (known) return known;
    if (field.message.file.proto.package === 'google.rpc') return 'Errors.' + field.message.name + 'Json';
    return nameOf(field.message);
  }
  if (field.scalar === ScalarType.FLOAT || field.scalar === ScalarType.DOUBLE) {
    return 'number | "NaN" | "Infinity" | "-Infinity"';
  }
  if (field.scalar === ScalarType.BOOL) return 'boolean';
  if (scalarStrings.has(field.scalar)) return 'string';
  if (field.scalar === ScalarType.BYTES) return 'string';
  return 'number';
}

function fieldType(field) {
  const type = valueType(field);
  if (field.fieldKind === 'map') return `Record<${field.mapKey === ScalarType.STRING ? 'string' : 'number'}, ${type}>`;
  if (field.fieldKind === 'list') return `(${type})[]`;
  if (field.fieldKind === 'message') return type + ' | null';
  return type;
}

function viewValue(field, value) {
  const known = field.message && special[field.message.typeName];
  if (known) return value;
  if (field.message) return `${nameOf(field.message)}.create(${value})`;
  return value;
}

function initialValue(field) {
  const value = 'input.' + field.jsonName;
  if (field.fieldKind === 'list') {
    const entry = viewValue(field, 'entry');
    return entry === 'entry' ? `${value}?.slice() ?? []` : `(${value} ?? []).map(entry => ${entry})`;
  }
  if (field.fieldKind === 'map') {
    const entry = viewValue(field, 'entry');
    return entry === 'entry'
      ? `{...${value}}`
      : `Object.fromEntries(Object.entries(${value} ?? {}).map(([key, entry]) => [key, ${entry}]))`;
  }
  if (field.fieldKind === 'message') return `${value} == null ? null : ${viewValue(field, value)}`;
  if (field.oneof || field.proto.proto3Optional) return value;
  if (field.enum) return value + ' ?? ' + nameOf(field.enum) + '.' + field.enum.values[0].name;
  const fallback =
    field.scalar === ScalarType.STRING || field.scalar === ScalarType.BYTES
      ? "''"
      : scalarStrings.has(field.scalar)
        ? "'0'"
        : field.scalar === ScalarType.BOOL
          ? 'false'
          : '0';
  return value + ' ?? ' + fallback;
}

function printEnum(out, desc) {
  const name = nameOf(desc).split('.').pop();
  // google.rpc.Status.code is an int32 on the wire, including in JSON errors.
  if (desc.typeName === 'google.rpc.Code') {
    out.print(`export enum ${name} {`);
    for (const value of desc.values) out.print(`  ${value.name} = ${value.number},`);
    out.print('}');
    return;
  }
  out.print(`export const ${name} = {`);
  for (const value of desc.values) out.print(`  ${value.name}: "${value.name}",`);
  out.print('} as const;');
  out.print(`export type ${name} = keyof typeof ${name};`);
}

function printWireShape(out, desc, name) {
  out.print(`export type ${name} = {`);
  for (const field of desc.fields) {
    if (!field.oneof) out.print(`    ${field.jsonName}${field.proto.proto3Optional ? '?' : ''}: ${fieldType(field)};`);
  }
  out.print('  }');
  // protojson omits unselected oneof members even with EmitUnpopulated.
  for (const group of desc.oneofs) {
    const alternatives = [undefined, ...group.fields].map((selected) => {
      const fields = group.fields.map((field) =>
        field === selected
          ? `${field.jsonName}: ${field.enum?.typeName === 'google.protobuf.NullValue' ? 'null' : `NonNullable<${fieldType(field)}>`}`
          : `${field.jsonName}?: never`,
      );
      return '{' + fields.join('; ') + '}';
    });
    out.print('  & (' + alternatives.join(' | ') + ')');
  }
  out.print(';');
}

function printMessage(out, desc, editable) {
  const name = nameOf(desc).split('.').pop();
  printWireShape(out, desc, name);
  if (!editable.has(desc.typeName) && !desc.nestedEnums.length && !desc.nestedMessages.length) return;
  out.print(`export namespace ${name} {`);
  if (editable.has(desc.typeName)) {
    out.print(`  export function create(input: Input<${name}> = {}): ${name} {`);
    out.print('    return {');
    for (const field of desc.fields.filter((field) => !field.oneof && !field.proto.proto3Optional))
      out.print(`      ${field.jsonName}: ${initialValue(field)},`);
    for (const field of desc.fields.filter((field) => field.proto.proto3Optional && !field.oneof))
      out.print(
        `      ...(input.${field.jsonName} === undefined ? {} : {${field.jsonName}: input.${field.jsonName}}),`,
      );
    for (const group of desc.oneofs) {
      const arms = group.fields.map((field) => {
        const value = 'input.' + field.jsonName;
        const present = field.enum?.typeName === 'google.protobuf.NullValue' ? '!== undefined' : '!= null';
        return `${value} ${present} ? {${field.jsonName}: ${viewValue(field, value)}} : `;
      });
      out.print('      ...(' + arms.join('') + '{}),');
    }
    out.print('    };');
    out.print('  }');
  }
  for (const nested of desc.nestedEnums) printEnum(out, nested);
  for (const nested of desc.nestedMessages) printMessage(out, nested, editable);
  out.print('}');
}

// Only messages instantiated by the application need runtime factories.
// Nested objects are copied so editing a draft cannot change a loaded resource.
const roots = `AttrUserValue AttrValueValue CommentTopicListOptions CreatePictureItemRequest DeletePictureItemRequest
DfDistanceFields DfDistanceListOptions DfDistanceRequest GalleryRequest GetCataloguePathRequest Item
ItemFields ItemLanguage ItemLink ItemListOptions ItemParentCacheFields ItemParentCacheListOptions
ItemParentCacheRequest ItemParentFields ItemParentListOptions ItemParentsRequest ItemVehicleTypeListOptions
ItemsRequest NewboxRequest PathRequest Picture PictureCrop PictureFields PictureItemFields
PictureItemListOptions PictureItemsRequest PictureListOptions PictureModerVoteListOptions PicturePathRequest
PicturesRequest PicturesVoteSummary PreviewPicturesRequest SaveItemLanguagesRequest.Change
SaveItemLinksRequest.Change SetPictureItemItemIDRequest UserFields`.split(/\s+/);

export function gatewayModels(schema, registry, spec) {
  const editable = new Set();
  function include(desc, set) {
    if (set.has(desc.typeName) || special[desc.typeName]) return;
    set.add(desc.typeName);
    for (const field of desc.fields) if (field.message) include(field.message, set);
  }
  for (const name of roots) include(registry.getMessage('goautowp.' + name), editable);
  const out = schema.generateFile('models.ts');
  out.print('// Generated from protobuf descriptors. Do not edit.');
  out.print("import type * as Errors from './es/google/rpc/error_details_pb';");
  out.print(
    'type Input<T> = T extends (infer E)[] ? Input<E>[] : T extends object ? { [K in keyof T]?: Input<T[K]> | undefined } : T;',
  );
  printEnum(out, registry.getEnum('google.rpc.Code'));
  printMessage(out, registry.getMessage('google.type.Date'), editable);
  printMessage(out, registry.getMessage('google.type.LatLng'), editable);
  for (const desc of spec.enums) printEnum(out, desc);
  for (const desc of spec.messages) printMessage(out, desc, editable);
  return nameOf;
}
