import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
export default defineConfig({
  plugins: [react()],
  clearScreen: false,
  server: {
    watch: { ignored: ["**/src-tauri/**", "**/build/**", "**/.tools/**"] },
  },
  build: {
    target: "es2020",
    rollupOptions: {
      output: {
        manualChunks: {
          react: ["react", "react-dom/client"],
          select: ["@radix-ui/react-select"],
        },
      },
    },
  },
});
