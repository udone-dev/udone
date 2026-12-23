import { $$component as _$$component } from "solid-js/refresh";
import { $$refresh as _$$refresh } from "solid-js/refresh";
import { $$registry as _$$registry } from "solid-js/refresh";
const _REGISTRY = _$$registry();
const Counter = _$$component(_REGISTRY, "Counter", function Counter2(props) {
  const [count, setCount] = createSignal(0);
  var _el$ = _tmpl$2();
  var _el$2 = _el$.firstChild;
  var _el$3 = _el$2.nextSibling;
  var _el$5 = _el$3.nextSibling;
  _$insert(_el$2, () => {
    return props.title;
  });
  _el$3._$$click = () => setCount((c) => c + 1);
  _$insert(_el$3, _$createComponent(Label, { get count() {
    return count();
  } }));
  _$insert(_el$, _$createComponent(Show, {
    get when() {
      return count() > 3;
    },
    get fallback() {
      return _tmpl$3();
    },
    get children() {
      return _tmpl$();
    }
  }), _el$5);
  _$insert(_el$5, _$createComponent(For, {
    get each() {
      return props.items;
    },
    children: (item) => (() => {
      var _el$7 = _tmpl$4();
      _$insert(_el$7, item);
      return _el$7;
    })()
  }));
  _$effect(() => count(), (_v$) => {
    _$setAttribute(_el$, "data-count", _v$);
  });
  return _el$;
}, {
  location: "src/Counter.tsx:17:15",
  signature: "cb231d12",
  dependencies: () => ({
    createSignal,
    _tmpl$2,
    _$insert,
    _$createComponent,
    Label,
    Show,
    _tmpl$3,
    _tmpl$,
    For,
    _tmpl$4,
    _$effect,
    _$setAttribute
  })
});
import { template as _$template } from "@solidjs/web";
import { insert as _$insert } from "@solidjs/web";
import { createComponent as _$createComponent } from "@solidjs/web";
import { effect as _$effect } from "@solidjs/web";
import { setAttribute as _$setAttribute } from "@solidjs/web";
import { delegateEvents as _$delegateEvents } from "@solidjs/web";
var _tmpl$ = /* @__PURE__ */ _$template(`<p>enough`);
var _tmpl$2 = /* @__PURE__ */ _$template(`<section class=counter><h1></h1><button type=button></button><ul>`);
var _tmpl$3 = /* @__PURE__ */ _$template(`<p>keep going`);
var _tmpl$4 = /* @__PURE__ */ _$template(`<li>`);
import { createSignal, For, Show } from "solid-js";
import Label from "./Label.tsx";
export default Counter;
_$delegateEvents(["click"]);
if (import.meta.hot) {
  import.meta.hot.accept();
  _$$refresh("vite", import.meta.hot, _REGISTRY);
}
