// Local rules for the effect and deferral budget. Each has its own rule id so
// the suppressions file counts them apart. They match syntax only, no types.

const HOOKS_DIR = 'web/src/app/hooks/';
const EFFECTS = new Set(['useEffect', 'useLayoutEffect']);
const HOOK_MODULES = new Set(['preact/hooks', 'preact/compat', 'react']);
const GLOBALS = new Set(['window', 'self', 'globalThis']);
const WRAPPERS = new Set(['TSAsExpression', 'TSNonNullExpression', 'TSSatisfiesExpression', 'TSTypeAssertion']);

const unwrap = (node) => {
  while (node && WRAPPERS.has(node.type)) node = node.expression;
  return node;
};

const propertyName = (member) => {
  if (!member.computed) return member.property.type === 'Identifier' ? member.property.name : '';
  return member.property.type === 'Literal' && typeof member.property.value === 'string' ? member.property.value : '';
};

const isGlobalCall = (node, name) => {
  const callee = unwrap(node.callee);
  if (callee.type === 'Identifier') return callee.name === name;
  if (callee.type !== 'MemberExpression' || propertyName(callee) !== name) return false;
  const object = unwrap(callee.object);
  return object.type === 'Identifier' && GLOBALS.has(object.name);
};

const mentions = (node, name, keys) => {
  if (!node || typeof node.type !== 'string') return false;
  if (node.type === 'Identifier' && node.name === name) return true;
  return (keys[node.type] ?? []).some((k) => {
    const child = node[k];
    return Array.isArray(child) ? child.some((c) => mentions(c, name, keys)) : mentions(child, name, keys);
  });
};

const noRawEffect = {
  meta: { type: 'problem', schema: [] },
  create(context) {
    const aliases = new Set(EFFECTS);
    return {
      ImportDeclaration(node) {
        if (!HOOK_MODULES.has(node.source.value)) return;
        for (const s of node.specifiers) {
          if (s.type === 'ImportSpecifier' && EFFECTS.has(s.imported.name ?? s.imported.value)) aliases.add(s.local.name);
        }
      },
      CallExpression(node) {
        const callee = unwrap(node.callee);
        const name = callee.type === 'Identifier' ? callee.name : callee.type === 'MemberExpression' ? propertyName(callee) : '';
        if (callee.type === 'Identifier' ? !aliases.has(name) : !EFFECTS.has(name)) return;
        context.report({
          node,
          message: `A raw ${name} is not allowed in a component file. Use a hook from ${HOOKS_DIR} (useFocusOnOpen, useFocusOnClose, usePollUntil, useSubscribe), or add one there for a shape that repeats.`,
        });
      },
    };
  },
};

const FIX = `Use a hook from ${HOOKS_DIR}: useFocusOnOpen or useFocusOnClose to focus after render, usePollUntil to wait for a condition.`;

const noDeferral = {
  meta: { type: 'problem', schema: [] },
  create(context) {
    const source = context.sourceCode;
    const report = (node, what) => context.report({ node, message: `${what} defers work to settle or focus. ${FIX}` });
    return {
      CallExpression(node) {
        if (isGlobalCall(node, 'requestAnimationFrame')) return report(node, 'requestAnimationFrame');
        if (isGlobalCall(node, 'queueMicrotask')) return report(node, 'queueMicrotask');
        if (!isGlobalCall(node, 'setTimeout')) return;
        const delay = unwrap(node.arguments[1]);
        const none = !delay || (delay.type === 'Literal' && delay.value === 0) || (delay.type === 'Identifier' && delay.name === 'undefined');
        if (none) return report(node, 'setTimeout with no delay');
        const sleeping = source.getAncestors(node).some((a) => {
          if (a.type !== 'NewExpression' || a.callee.type !== 'Identifier' || a.callee.name !== 'Promise') return false;
          const executor = a.arguments[0];
          const resolver = executor?.params?.[0];
          return resolver?.type === 'Identifier' && mentions(node.arguments[0], resolver.name, source.visitorKeys);
        });
        if (sleeping) report(node, 'A sleep promise');
      },
    };
  },
};

const MARKDOWN_RENDERERS = new Set(['renderMarkdown', 'renderRestrictedMarkdown', 'renderRestrictedInline', 'approvalMarkdown']);
const HTML_PROPERTIES = new Set(['innerHTML', 'outerHTML']);
const HTML_METHODS = new Set(['insertAdjacentHTML', 'createContextualFragment', 'setHTMLUnsafe']);
const HTML_WRITERS = new Set(['write', 'writeln']);

const memberName = (member) => {
  if (!member.computed) return propertyName(member);
  const p = member.property;
  return p.type === 'TemplateLiteral' && p.expressions.length === 0 ? p.quasis[0].value.cooked : propertyName(member);
};

const keyName = (property) => {
  if (property.computed) return '';
  if (property.key.type === 'Identifier') return property.key.name;
  return property.key.type === 'Literal' ? String(property.key.value) : '';
};

// The whole __html value must be one call of a markdown renderer.
const isRenderedMarkdown = (value) => {
  if (!value || value.type !== 'ObjectExpression' || value.properties.length !== 1) return false;
  const [property] = value.properties;
  if (property.type !== 'Property' || keyName(property) !== '__html') return false;
  const call = unwrap(property.value);
  return call.type === 'CallExpression' && unwrap(call.callee).type === 'Identifier' && MARKDOWN_RENDERERS.has(unwrap(call.callee).name);
};

const noRawHtml = {
  meta: { type: 'problem', schema: [] },
  create(context) {
    const report = (node, what) =>
      context.report({ node, message: `${what} puts HTML on the page without the shared renderer. Render markdown with renderMarkdown (web/src/app/markdown.ts), or its restricted variants for short text.` });
    return {
      JSXAttribute(node) {
        const name = node.name.type === 'JSXIdentifier' ? node.name.name : '';
        if (name === 'srcDoc') return report(node, 'srcDoc');
        if (name !== 'dangerouslySetInnerHTML') return;
        const container = node.value;
        if (container?.type !== 'JSXExpressionContainer' || !isRenderedMarkdown(unwrap(container.expression))) report(node, 'dangerouslySetInnerHTML with a value that is not one markdown renderer call');
      },
      Property(node) {
        if (keyName(node) === 'dangerouslySetInnerHTML' && !isRenderedMarkdown(unwrap(node.value))) report(node, 'dangerouslySetInnerHTML with a value that is not one markdown renderer call');
      },
      AssignmentExpression(node) {
        const left = unwrap(node.left);
        if (left.type === 'MemberExpression' && HTML_PROPERTIES.has(memberName(left))) report(node, `An assignment to ${memberName(left)}`);
      },
      CallExpression(node) {
        const callee = unwrap(node.callee);
        if (callee.type !== 'MemberExpression') return;
        const name = memberName(callee);
        const object = unwrap(callee.object);
        if (HTML_METHODS.has(name)) report(node, name);
        else if (HTML_WRITERS.has(name) && object.type === 'Identifier' && object.name === 'document') report(node, `document.${name}`);
      },
    };
  },
};

const SHIP_HOME = /(^|\/)src\/app\/shipAddress\.ts$|\.test\.tsx?$/;
const SHIP_PATH = /\/(ships|bridge|stations)\//;
// These two also name routes that address no ship, so only a value filled in right after them counts.
const SHIP_PREFIX = /\/(inbox|item)\/$/;
// `ships/` with no leading slash, but not the end of a longer word.
const BARE_SHIPS = /(^|[^\w-])ships\/$/;

const noHandShipUrl = {
  meta: { type: 'problem', schema: [] },
  create(context) {
    if (SHIP_HOME.test(context.filename)) return {};
    const report = (node) => context.report({ node, message: 'A ship URL spelled by hand drops its station. Build it with web/src/app/shipAddress.ts.' });
    return {
      Literal(node) {
        if (typeof node.value !== 'string') return;
        const joined = node.parent.type === 'BinaryExpression' && node.parent.operator === '+';
        if (SHIP_PATH.test(node.value) || (joined && SHIP_PREFIX.test(node.value))) report(node);
      },
      TemplateLiteral(node) {
        if (node.quasis.some((q) => SHIP_PATH.test(q.value.raw) || (!q.tail && (SHIP_PREFIX.test(q.value.raw) || BARE_SHIPS.test(q.value.raw))))) report(node);
      },
    };
  },
};

export default { rules: { 'no-raw-effect': noRawEffect, 'no-deferral': noDeferral, 'no-raw-html': noRawHtml, 'no-hand-ship-url': noHandShipUrl } };
