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
    rolldownOptions: {
      output: {
        codeSplitting: {
          groups: [
            { name: "react", test: /node_modules[\\/](react|react-dom)[\\/]/ },
            { name: "select", test: /node_modules[\\/]@radix-ui[\\/]react-select[\\/]/ },
          ],
        },
      },
    },
  },
});
