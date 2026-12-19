import {readdirSync, readFileSync, writeFileSync} from 'node:fs';
import {join} from 'node:path';
import {fileURLToPath} from 'node:url';
import ts from 'typescript';

// protoc-gen-ng 3 emits getters returning T | undefined, but its AsObject
// declarations only allow omitting the property. Messages implement AsObject
// structurally and can themselves be passed to other message constructors.
const directory = fileURLToPath(new URL('../src/grpc/', import.meta.url));
for (const name of readdirSync(directory, {recursive: true})) {
  if (!name.endsWith('.pb.ts')) continue;
  const path = join(directory, name);
  const source = readFileSync(path, 'utf8');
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
  if (output !== source) writeFileSync(path, output);
}
