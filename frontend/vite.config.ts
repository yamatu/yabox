import path from 'node:path';
import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      '@': path.resolve(__dirname, './src'),
    },
  },
  server: {
    port: 5173,
    proxy: {
      '/gw': {
        target: 'http://127.0.0.1:8080',
        changeOrigin: true,
      },
      '/feed': {
        target: 'http://127.0.0.1:8080',
        changeOrigin: true,
      },
    },
  },
  build: {
    outDir: 'dist',
    assetsDir: 'static',
    sourcemap: false,
    rollupOptions: {
      output: {
        entryFileNames: 'static/e-[hash].js',
        chunkFileNames: 'static/c-[hash].js',
        assetFileNames: 'static/a-[hash][extname]',
      },
    },
  },
});
