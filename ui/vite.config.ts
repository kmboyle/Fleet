import { svelte } from '@sveltejs/vite-plugin-svelte'
import { defineConfig } from 'vite'

// In dev an agent (or a hub, with FLEET_API) runs alongside Vite; in
// production it serves the build.
export default defineConfig({
  plugins: [svelte()],
  server: {
    proxy: { '/api': process.env.FLEET_API ?? 'http://localhost:8087' },
  },
})
