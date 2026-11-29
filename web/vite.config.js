import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import { resolve } from 'path';

export default defineConfig({
  plugins: [react()],
  // Served under /propagate/ (public reverse proxy; the Go server mounts the
  // same tree at /propagate/ and redirects / and /ui/touch there). Every asset
  // URL the build emits is prefixed, so the bundle works at either origin.
  base: '/propagate/',
  build: {
    outDir: 'dist',
    rollupOptions: {
      input: {
        // "/" — the paper control center (Surface B)
        main: resolve(__dirname, 'index.html'),
        // "/ui/touch" — the rack instrument face (Surface A · Round 2)
        touch: resolve(__dirname, 'touch.html'),
      },
    },
  },
  // Dev proxy. Default: a local daemon on :8090. PROPAGATE_API points it
  // elsewhere, e.g. the real unit through its public address:
  //   PROPAGATE_API=https://shortsfieldstation.org npm run dev
  // Careful: signed in that way, every button acts on the real rack.
  server: {
    proxy: {
      '/propagate/api': { target: process.env.PROPAGATE_API || 'http://localhost:8090', changeOrigin: true, secure: true },
      '/api': { target: process.env.PROPAGATE_API || 'http://localhost:8090', changeOrigin: true, secure: true },
    },
  },
  test: {
    environment: 'jsdom',
    globals: false,
    include: ['src/**/*.test.{js,jsx}'],
  },
});
