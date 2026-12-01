/* Collie's browser UI, composed of classic scripts. */
const collieApp = (() => {
  "use strict";
  const state = Object.create(null);
  const modules = [];
  return {
    register(init) { modules.push(init(state)); },
    start() {
      // Install live bindings before any initializer runs, as in a single scope.
      for (const module of modules) {
        const { value: bindings } = module.next();
        if (bindings) Object.defineProperties(state, Object.getOwnPropertyDescriptors(bindings));
      }
      // Resume in page script order. Each module initializes synchronously.
      for (const module of modules) module.next();
      modules.length = 0;
    },
  };
})();
