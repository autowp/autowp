#!/usr/bin/env node
import {createRegistry, getOption} from '@bufbuild/protobuf';
import {createEcmaScriptPlugin, runNodeJs} from '@bufbuild/protoplugin';

import {gatewayModels} from './gateway-models.mjs';

function fieldNamed(message, name) {
  const field = message.fields.find((candidate) => candidate.jsonName === name || candidate.name === name);
  if (!field) throw new Error(`Unknown field ${message.typeName}.${name}`);
  return field;
}

function patchTypes(out, method, rule, fields, modelName) {
  const resource = fieldNamed(method.input, rule.body);
  const match = /\{(\w+)\.(\w+)\}/.exec(rule.pattern.value);
  if (rule.pattern.case !== 'patch' || match?.[1] !== resource.name) {
    throw new Error(`Unsupported PATCH binding for ${method.name}`);
  }
  const id = fieldNamed(resource.message, match[2]);
  const resourceType = `Models.${modelName(resource.message)}`;
  const body = [];
  let needsBodyType = false;
  const seen = new Set();
  for (const {name, clearOnNull} of fields) {
    const field = fieldNamed(resource.message, name);
    if (name !== field.name || field === id || seen.has(name)) {
      throw new Error(`Invalid PATCH field ${method.name}.${name}`);
    }
    seen.add(name);
    const types = [`NonNullable<${resourceType}['${field.jsonName}']>`];
    if (clearOnNull) types.push('null');
    if (clearOnNull || field.fieldKind === 'message') needsBodyType = true;
    body.push(`  ${field.jsonName}?: ${types.join(' | ')};`);
  }
  const keys = fields.map(({name}) => JSON.stringify(fieldNamed(resource.message, name).jsonName)).join(' | ');
  if (!needsBodyType) out.print(`export type ${resource.message.name}PatchField = ${keys};`);
  if (needsBodyType) {
    out.print(`export type ${resource.message.name}Patch = {`);
    for (const line of body) out.print(line);
    out.print('};');
  }
}

function generate(schema) {
  const registry = createRegistry(...schema.allFiles);
  const http = registry.getExtension('google.api.http');
  const out = schema.generateFile('http-types.d.ts');
  out.print('// Generated from spec.proto. Do not edit.');
  out.print("import type * as Models from './models';");
  const users = registry.getService('goautowp.Users');
  const modelName = gatewayModels(schema, registry, users.file);
  const patchOption = registry.getExtension('goautowp.http_patch_field');
  for (const service of users.file.services) {
    for (const method of service.methods) {
      const fields = getOption(method, patchOption);
      if (fields.length) patchTypes(out, method, getOption(method, http), fields, modelName);
    }
  }
}

runNodeJs(createEcmaScriptPlugin({name: 'protoc-gen-http-types', generateTs: generate, generateDts: generate}));
