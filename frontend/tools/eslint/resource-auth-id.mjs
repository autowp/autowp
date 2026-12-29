const authSignals = new Set([
  'authenticated',
  'canEdit',
  'hasRole',
  'isAuth',
  'isAuthenticated',
  'isLogged',
  'isModer',
]);

function propertyName(node) {
  return node.computed ? node.property.value : node.property.name;
}

function option(options, name) {
  return options.properties.find(
    (entry) => entry.type === 'Property' && !entry.computed && (entry.key.name ?? entry.key.value) === name,
  )?.value;
}

function walk(source, root, callback) {
  function visit(node) {
    callback(node);
    for (const key of source.visitorKeys[node.type] ?? []) {
      const child = node[key];
      if (Array.isArray(child)) {
        for (const entry of child) if (entry) visit(entry);
      } else if (child) {
        visit(child);
      }
    }
  }
  if (root) visit(root);
}

// Compare calls rather than object keys, labels or comments.
function authReads(source, root) {
  const reads = new Map();
  walk(source, root, (node) => {
    if (node.type !== 'CallExpression') return;
    const {callee} = node;
    const name = callee.type === 'MemberExpression' ? propertyName(callee) : callee.name;
    if (authSignals.has(name)) {
      reads.set(
        source
          .getTokens(node)
          .map((token) => token.value)
          .join(''),
        name,
      );
    }
  });
  return reads;
}

const sessionSignals = new Set(['authenticated', 'isAuth', 'isAuthenticated', 'isLogged']);
const personalFields = new Map([
  ['ItemFields', new Set(['canEditSpecs'])],
  ['PictureFields', new Set(['commentsCount', 'moderVoted', 'rights', 'subscribed', 'votes'])],
]);

function importedName(source, node, module) {
  const binding = node.type === 'MemberExpression' ? node.object : node;
  if (binding.type !== 'Identifier') return;
  let scope = source.getScope(node);
  while (scope && !scope.set.has(binding.name)) scope = scope.upper;
  const def = scope?.set.get(binding.name)?.defs[0];
  if (def?.type !== 'ImportBinding' || def.parent.source.value !== module) return;
  if (node.type === 'MemberExpression') {
    return def.node.type === 'ImportNamespaceSpecifier' ? propertyName(node) : undefined;
  }
  return def.node.imported?.name;
}

function personalRequest(source, stream) {
  let field;
  walk(source, stream, (node) => {
    if (field) return;
    if (
      node.type === 'CallExpression' &&
      importedName(source, node.callee, 'app/picture/picture-page-support') === 'picturePageRequest'
    ) {
      field = 'picturePageRequest';
      return;
    }
    if (
      node.type !== 'CallExpression' ||
      node.callee.type !== 'MemberExpression' ||
      propertyName(node.callee) !== 'create' ||
      node.arguments[0]?.type !== 'ObjectExpression'
    )
      return;
    const fields = personalFields.get(importedName(source, node.callee.object, '@grpc/models'));
    if (!fields) return;
    for (const name of fields) {
      const value = option(node.arguments[0], name);
      if (value?.type === 'Literal' && value.value === true) {
        field = name;
        return;
      }
    }
  });
  return field;
}

export default {
  meta: {
    type: 'problem',
    schema: [],
    messages: {
      personal: 'Include authentication in rxResource params and id because {{field}} depends on the current user.',
      missing: 'Include {{read}} in the rxResource id to separate anonymous and signed-in SSR snapshots.',
    },
  },
  create(context) {
    const source = context.sourceCode;
    return {
      CallExpression(node) {
        const {
          callee,
          arguments: [options],
        } = node;
        if (options?.type !== 'ObjectExpression') return;
        if (importedName(source, callee, '@angular/core/rxjs-interop') !== 'rxResource') return;

        const id = option(options, 'id');
        const params = option(options, 'params');
        if (!id) return;
        const reads = authReads(source, params);
        if (![...reads.values()].some((name) => sessionSignals.has(name))) {
          const field = personalRequest(source, option(options, 'stream'));
          if (field) context.report({node: params ?? id, messageId: 'personal', data: {field}});
        }
        const included = authReads(source, id);
        for (const read of reads.keys()) {
          if (!included.has(read)) context.report({node: id, messageId: 'missing', data: {read}});
        }
      },
    };
  },
};
