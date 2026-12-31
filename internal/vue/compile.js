// What a vue plugin would ask of @vue/compiler-sfc for one file, as
// @vitejs/plugin-vue does: its script with the template, and its styles. In
// dev the template is a render function of its own, and the component is
// registered with Vue's HMR runtime, so that an edit can rerender it in place.
globalThis.udoneCompile = function (source, filename, id, dev) {
  const sfc = globalThis.VueSFC;
  const { descriptor: d, errors } = sfc.parse(source, { filename, sourceMap: false });
  if (errors.length) throw new Error(String(errors[0]));
  const scoped = d.styles.some((s) => s.scoped);
  const scopeId = "data-v-" + id;
  let script = "const _sfc_main = {}";
  let lang = "js";
  let bindings;
  if (d.script || d.scriptSetup) {
    const s = sfc.compileScript(d, { id, inlineTemplate: !dev, genDefaultAs: "_sfc_main", templateOptions: { scoped } });
    script = s.content;
    lang = s.lang || "js";
    bindings = s.bindings;
  }
  if (d.template && (dev || !d.scriptSetup)) {
    const t = sfc.compileTemplate({
      source: d.template.content, filename, id, scoped,
      compilerOptions: { bindingMetadata: bindings, scopeId: scoped ? scopeId : undefined },
    });
    if (t.errors.length) throw new Error(String(t.errors[0]));
    script += "\n" + t.code.replace(/\nexport function render\(/, "\nfunction render(") + "\n_sfc_main.render = render";
  }
  if (scoped) script += "\n_sfc_main.__scopeId = " + JSON.stringify(scopeId);
  if (dev) {
    script += "\n_sfc_main.__hmrId = " + JSON.stringify(id) +
      "\ntypeof __VUE_HMR_RUNTIME__ !== 'undefined' && __VUE_HMR_RUNTIME__.createRecord(_sfc_main.__hmrId, _sfc_main)";
  }
  script += "\nexport default _sfc_main";
  const css = d.styles.map((st) => {
    const c = sfc.compileStyle({ source: st.content, filename, id: scopeId, scoped: st.scoped });
    if (c.errors.length) throw new Error(String(c.errors[0]));
    return c.code;
  });
  return JSON.stringify({ script, lang, css });
};
