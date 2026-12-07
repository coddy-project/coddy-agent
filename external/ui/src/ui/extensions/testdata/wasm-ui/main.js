export async function activate(coddy) {
  const bytes = await coddy.assets.bytes("module.wasm");
  const { instance } = await WebAssembly.instantiate(bytes, {});
  coddy.ui.registerPage({
    id: "wasm-demo",
    title: "WASM demo",
    mount(element) {
      element.textContent = `2 + 3 = ${instance.exports.add(2, 3)}`;
    },
  });
}
