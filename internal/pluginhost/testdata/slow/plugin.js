// A plugin for the tests of pages that die or hang: its hook takes a while
// for wait.slow, saying so on globalThis.waiting, and never ends for
// hang.slow.
export default () => ({
  name: "slow",
  transform: {
    filter: { id: /\.slow$/ },
    async handler(code, id) {
      if (id === "hang.slow") for (;;);
      if (id === "wait.slow") {
        globalThis.waiting = true;
        await new Promise((resolve) => setTimeout(resolve, 500));
      }
      return `${code} ${id}`;
    },
  },
});
