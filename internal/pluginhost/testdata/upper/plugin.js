// A plugin for the tests: it upper-cases the files whose names end in .up,
// after trying to reach a host the page may not.
let reached = "no";
try {
  await fetch("https://registry.npmjs.org/", { mode: "no-cors" });
  reached = "yes";
} catch {}

export default ({ command }) => ({
  name: "upper",
  transform: {
    filter: { id: /\.up$/i },
    handler: (code, id) => (id === "skip.up" ? null : `${code.toUpperCase()} ${command} reached:${reached}`),
  },
});
