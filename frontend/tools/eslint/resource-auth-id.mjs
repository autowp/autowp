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

// Only compare actual calls. A label, comment or object key named "authenticated"
// cannot distinguish the server's anonymous snapshot from a signed-in client.
function authReads(source, root) {
  const reads = new Set();
  function visit(node) {
    if (node.type === 'CallExpression') {
      const {callee} = node;
      const name = callee.type === 'MemberExpression' ? propertyName(callee) : callee.name;
      if (authSignals.has(name)) {
        reads.add(
          source
            .getTokens(node)
            .map((token) => token.value)
            .join(''),
        );
      }
    }
    for (const key of source.visitorKeys[node.type] ?? []) {
      const child = node[key];
      if (Array.isArray(child)) {
        for (const entry of child) if (entry) visit(entry);
      } else if (child) {
        visit(child);
      }
    }
  }
  visit(root);
  return reads;
}

export default {
  meta: {
    type: 'problem',
    schema: [],
    messages: {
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
        const namespace = callee.type === 'MemberExpression' && propertyName(callee) === 'rxResource';
        const binding = namespace ? callee.object : callee;
        if (binding.type !== 'Identifier') return;
        let scope = source.getScope(node);
        while (scope && !scope.set.has(binding.name)) scope = scope.upper;
        const def = scope?.set.get(binding.name)?.defs[0];
        if (def?.type !== 'ImportBinding' || def.parent.source.value !== '@angular/core/rxjs-interop') return;
        if (namespace ? def.node.type !== 'ImportNamespaceSpecifier' : def.node.imported?.name !== 'rxResource') return;

        const id = option(options, 'id');
        const params = option(options, 'params');
        if (!id || !params) return;
        const included = authReads(source, id);
        for (const read of authReads(source, params)) {
          if (!included.has(read)) context.report({node: id, messageId: 'missing', data: {read}});
        }
      },
    };
  },
};
