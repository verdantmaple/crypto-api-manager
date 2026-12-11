import { defineConfig } from "vite";
import vue from "@vitejs/plugin-vue";
import AutoImport from "unplugin-auto-import/vite";
import Components from "unplugin-vue-components/vite";
import { NaiveUiResolver } from "unplugin-vue-components/resolvers";
import { resolve } from "path";

export default defineConfig({
  plugins: [
    vue(),
    AutoImport({
      imports: [
        "vue",
        "vue-router",
        "pinia",
        {
          "naive-ui": [
            "useDialog",
            "useMessage",
            "useNotification",
            "useLoadingBar",
          ],
        },
      ],
      dts: "src/auto-imports.d.ts",
    }),
    Components({
      resolvers: [NaiveUiResolver()],
      dts: "src/components.d.ts",
    }),
  ],
  resolve: {
    alias: {
      "@": resolve(__dirname, "src"),
      "@services": resolve(__dirname, "bindings/github.com/crypto-manager/internal/services"),
      "@models": resolve(__dirname, "bindings/github.com/crypto-manager/internal/models"),
      "@exchanges": resolve(__dirname, "bindings/github.com/crypto-manager/internal/exchanges"),
    },
  },
  server: {
    host: "0.0.0.0",
    strictPort: true,
  },
});
