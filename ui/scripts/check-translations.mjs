import { readdirSync, readFileSync } from "node:fs";
import { dirname, extname, join, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { NodeTypes } from "@vue/compiler-dom";
import ts from "typescript";
import { parse } from "vue/compiler-sfc";

const repo = fileURLToPath(new URL("../../", import.meta.url));
const source = join(repo, "ui", "src");
const translator = join(source, "i18n");
const translations = JSON.parse(
  readFileSync(join(source, "translations.json"), "utf8"),
);
const diagnostics = [];

function* files(directory) {
  for (const entry of readdirSync(directory, { withFileTypes: true }).sort(
    (a, b) => a.name.localeCompare(b.name),
  )) {
    const filename = join(directory, entry.name);
    if (entry.isDirectory() && filename !== join(source, "generated")) {
      yield* files(filename);
    } else if (entry.isFile() && /\.(?:[cm]?[jt]sx?|vue)$/.test(entry.name)) {
      yield filename;
    }
  }
}

function unwrap(node) {
  while (
    node &&
    (ts.isParenthesizedExpression(node) ||
      ts.isAsExpression(node) ||
      ts.isSatisfiesExpression(node) ||
      ts.isNonNullExpression(node) ||
      ts.isTypeAssertionExpression(node))
  ) {
    node = node.expression;
  }
  return node;
}

function isOmitted(node) {
  return (
    !node ||
    ts.isVoidExpression(node) ||
    (ts.isIdentifier(node) && node.text === "undefined")
  );
}

function literals(node) {
  node = unwrap(node);
  if (!node) return [];
  if (ts.isStringLiteralLike(node)) return [node];
  if (ts.isConditionalExpression(node))
    return [...literals(node.whenTrue), ...literals(node.whenFalse)];
  if (
    ts.isBinaryExpression(node) &&
    (node.operatorToken.kind === ts.SyntaxKind.QuestionQuestionToken ||
      node.operatorToken.kind === ts.SyntaxKind.BarBarToken)
  ) {
    return [...literals(node.left), ...literals(node.right)];
  }
  return [];
}

function providedKeys(node) {
  node = unwrap(node);
  if (isOmitted(node)) return new Set();
  if (!ts.isObjectLiteralExpression(node)) return;
  const keys = new Set();
  for (const property of node.properties) {
    const name = property.name;
    if (!name) return;
    const key = ts.isComputedPropertyName(name)
      ? unwrap(name.expression)
      : name;
    if (
      ts.isStringLiteralLike(key) ||
      ts.isNumericLiteral(key) ||
      (!ts.isComputedPropertyName(name) && ts.isIdentifier(key))
    )
      keys.add(key.text);
    else return;
  }
  return keys;
}

function placeholders(text) {
  return new Set(Array.from(text.matchAll(/\{(\w+)\}/g), ([, name]) => name));
}

function difference(expected, actual) {
  return [...expected]
    .filter((name) => !actual.has(name))
    .sort()
    .map((name) => `{${name}}`)
    .join("、");
}

function checkCall(args, report) {
  const messages = literals(args[0]);
  if (!messages.length) return;
  const keys = providedKeys(args[1]);
  const context = unwrap(args[2]);
  const contexts = isOmitted(context) ? [undefined] : literals(context);
  for (const message of messages) {
    const expected = placeholders(message.text);
    if (keys) {
      const missing = difference(expected, keys);
      if (missing)
        report(
          message,
          `调用缺少占位符参数 ${missing}（${JSON.stringify(message.text)}）`,
        );
    }
    for (const namespace of contexts) {
      if (
        namespace &&
        (!namespace.text || namespace.text.trim() !== namespace.text)
      ) {
        report(namespace, "翻译 context 必须非空且首尾无空白");
        continue;
      }
      const key = namespace
        ? `${namespace.text}.${message.text}`
        : message.text;
      if (
        !Object.hasOwn(translations, key) ||
        typeof translations[key] !== "string"
      ) {
        report(message, `缺少英文翻译 ${JSON.stringify(key)}`);
        continue;
      }
      const actual = placeholders(translations[key]);
      const missing = difference(expected, actual);
      const extra = difference(actual, expected);
      if (missing || extra) {
        const details = [missing && `缺少 ${missing}`, extra && `多出 ${extra}`]
          .filter(Boolean)
          .join("，");
        report(
          message,
          `英文翻译 ${JSON.stringify(key)} 的占位符不一致（${details}）`,
        );
      }
    }
  }
}

function translationImports(filename, script) {
  const named = new Map();
  const namespaces = new Map();
  for (const statement of script.statements) {
    if (
      !ts.isImportDeclaration(statement) ||
      !ts.isStringLiteral(statement.moduleSpecifier)
    )
      continue;
    const path = statement.moduleSpecifier.text;
    if (
      !path.startsWith(".") ||
      resolve(dirname(filename), path).replace(/\.ts$/, "") !== translator
    )
      continue;
    const clause = statement.importClause;
    const bindings = clause?.namedBindings;
    if (clause?.isTypeOnly || !bindings) continue;
    if (ts.isNamespaceImport(bindings))
      namespaces.set(bindings.name.text, bindings);
    else
      for (const binding of bindings.elements) {
        if (
          !binding.isTypeOnly &&
          (binding.propertyName ?? binding.name).text === "t"
        )
          named.set(binding.name.text, binding);
      }
  }
  return { named, namespaces };
}

function checkTree(script, bindings, startLine, filename, checker) {
  function isBound(identifier, imports) {
    const declaration = imports.get(identifier.text);
    return (
      declaration &&
      (!checker ||
        checker
          .getSymbolAtLocation(identifier)
          ?.declarations?.includes(declaration))
    );
  }

  function visit(node) {
    if (ts.isCallExpression(node)) {
      const callee = unwrap(node.expression);
      const isTranslation =
        (ts.isIdentifier(callee) && isBound(callee, bindings.named)) ||
        (ts.isPropertyAccessExpression(callee) &&
          callee.name.text === "t" &&
          ts.isIdentifier(callee.expression) &&
          isBound(callee.expression, bindings.namespaces));
      if (isTranslation) {
        checkCall(node.arguments, (at, message) => {
          const line =
            startLine +
            script.getLineAndCharacterOfPosition(at.getStart(script)).line;
          diagnostics.push(`${relative(repo, filename)}:${line}: ${message}`);
        });
      }
    }
    ts.forEachChild(node, visit);
  }
  visit(script);
}

function checkScript(filename, content, startLine, extension) {
  const name = filename + extension;
  const script = ts.createSourceFile(
    name,
    content,
    ts.ScriptTarget.Latest,
    true,
  );
  const bindings = translationImports(filename, script);
  if (bindings.named.size || bindings.namespaces.size) {
    const options = { noLib: true, noResolve: true, allowJs: true };
    const host = ts.createCompilerHost(options);
    host.getSourceFile = (path) => (path === name ? script : undefined);
    const checker = ts.createProgram([name], options, host).getTypeChecker();
    checkTree(script, bindings, startLine, filename, checker);
  }
  return bindings;
}

function checkTemplate(node, bindings, filename) {
  function checkExpression(expression, statements = false) {
    if (!expression || expression.isStatic) return;
    const content = statements
      ? expression.content
      : `(${expression.content}\n)`;
    const script = ts.createSourceFile(
      "template.ts",
      content,
      ts.ScriptTarget.Latest,
      true,
    );
    checkTree(script, bindings, expression.loc.start.line, filename);
  }

  if (node.type === NodeTypes.INTERPOLATION) checkExpression(node.content);
  if (node.type === NodeTypes.ELEMENT) {
    for (const prop of node.props) {
      if (prop.type !== NodeTypes.DIRECTIVE) continue;
      checkExpression(prop.arg);
      checkExpression(
        prop.name === "for" ? prop.forParseResult?.source : prop.exp,
        prop.name === "on",
      );
    }
  }
  for (const child of node.children ?? [])
    checkTemplate(child, bindings, filename);
}

for (const filename of files(source)) {
  const content = readFileSync(filename, "utf8");
  if (extname(filename) !== ".vue") {
    checkScript(filename, content, 1, "");
    continue;
  }
  const { descriptor } = parse(content, { filename });
  const bindings = { named: new Map(), namespaces: new Map() };
  for (const block of [descriptor.script, descriptor.scriptSetup]) {
    if (!block) continue;
    const imports = checkScript(
      filename,
      block.content,
      block.loc.start.line,
      `.${block.lang || "js"}`,
    );
    for (const [name, declaration] of imports.named)
      bindings.named.set(name, declaration);
    for (const [name, declaration] of imports.namespaces)
      bindings.namespaces.set(name, declaration);
  }
  if (
    descriptor.template?.ast &&
    (bindings.named.size || bindings.namespaces.size)
  ) {
    checkTemplate(descriptor.template.ast, bindings, filename);
  }
}

for (const diagnostic of new Set(diagnostics)) console.error(diagnostic);
if (diagnostics.length) process.exitCode = 1;
