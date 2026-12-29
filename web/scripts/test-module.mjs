import fs from 'node:fs';
import path from 'node:path';
import vm from 'node:vm';
import ts from 'typescript';

const webRoot = path.resolve(import.meta.dirname, '..');
const scripts = new Map();
const jsx = (type, props) => ({ type, props });

// Cache compilation only. Every load gets fresh module state and test doubles.
export function loadModule(file, imports = {}, globals = {}) {
  const filename = path.resolve(webRoot, file);
  if (!scripts.has(filename)) {
    const { outputText } = ts.transpileModule(fs.readFileSync(filename, 'utf8'), {
      compilerOptions: {
        module: ts.ModuleKind.CommonJS,
        target: ts.ScriptTarget.ES2022,
        jsx: ts.JsxEmit.ReactJSX
      },
      fileName: filename
    });
    scripts.set(filename, new vm.Script(outputText, { filename }));
  }
  const module = { exports: {} };
  scripts.get(filename).runInNewContext({
    console,
    ...globals,
    exports: module.exports,
    module,
    require(id) {
      if (typeof imports === 'function') return imports(id);
      if (Object.hasOwn(imports, id)) return imports[id];
      if (id === 'react/jsx-runtime') return { jsx, jsxs: jsx };
      throw new Error(`Unexpected import ${id} in ${file}`);
    }
  });
  return module.exports;
}

// Onboarding shares constants between its mobile and desktop modules.
export function loadRelativeModule(file, cache = new Map()) {
  const filename = path.resolve(file);
  if (!cache.has(filename)) {
    const exports = loadModule(filename, (id) => {
      if (!id.startsWith('.')) throw new Error(`Unexpected import ${id} in ${file}`);
      const target = path.resolve(path.dirname(filename), id.endsWith('.ts') ? id : id + '.ts');
      return loadRelativeModule(target, cache);
    });
    cache.set(filename, exports);
  }
  return cache.get(filename);
}
