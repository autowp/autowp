import {cpSync, readdirSync, readFileSync, unlinkSync, writeFileSync} from 'node:fs';
import {join} from 'node:path';
import {fileURLToPath} from 'node:url';
import ts from 'typescript';

// protoc-gen-ng 3 emits getters returning T | undefined, but its AsObject
// declarations only allow omitting the property. Messages implement AsObject
// structurally and can themselves be passed to other message constructors.
export function adaptMessageTypes(source, path) {
  const offsets = [];
  function visit(node) {
    if (ts.isInterfaceDeclaration(node) && node.name.text === 'AsObject') {
      for (const member of node.members) {
        if (
          ts.isPropertySignature(member) &&
          member.questionToken &&
          member.type &&
          !member.type.getText().includes('undefined')
        ) {
          offsets.push(member.type.end);
        }
      }
    }
    ts.forEachChild(node, visit);
  }
  visit(ts.createSourceFile(path, source, ts.ScriptTarget.Latest, true));
  let output = source;
  if (offsets.length) {
    let start = 0;
    const parts = offsets.map((end) => {
      const part = source.slice(start, end);
      start = end;
      return part;
    });
    output = [...parts, source.slice(start)].join(' | undefined');
  }
  // Message constructors apply protobuf defaults to missing and undefined
  // inputs alike. Keep required properties required on the resulting object.
  if (output.includes('constructor(_value?: RecursivePartial<')) {
    output = output.replaceAll('constructor(_value?: RecursivePartial<', 'constructor(_value?: MessageInput<');
    output += '\ntype MessageInput<T> = { [K in keyof T]?: RecursivePartial<T>[K] | undefined };\n';
  }
  return output;
}

if (import.meta.main) {
  const target = fileURLToPath(new URL('../src/grpc/', import.meta.url));
  const directory = process.argv[2] ?? target;
  const files = new Set(readdirSync(directory, {recursive: true}));
  if (!files.has('spec.pb.ts')) throw new Error('Missing generated spec.pb.ts');
  for (const name of files) {
    if (!name.endsWith('.pb.ts')) continue;
    const path = join(directory, name);
    const source = readFileSync(path, 'utf8');
    const output = adaptMessageTypes(source, path);
    if (output !== source) writeFileSync(path, output);
  }
  if (directory !== target) {
    cpSync(directory, target, {recursive: true});
    // protoc leaves stubs behind when imports disappear from spec.proto.
    for (const name of readdirSync(target, {recursive: true})) {
      if (files.has(name) || !/\.pb(?:sc|conf)?\.ts$/.test(name)) continue;
      const path = join(target, name);
      if (readFileSync(path, 'utf8').slice(0, 256).includes('// THIS IS A GENERATED FILE')) unlinkSync(path);
    }
  }
}
