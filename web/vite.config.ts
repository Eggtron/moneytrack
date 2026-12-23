import { writeFileSync } from 'node:fs'
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

export default defineConfig({
  plugins: [
    react(),
    // Go's embed needs the directory to exist in a fresh checkout.
    { name: 'keep-dist', closeBundle: () => writeFileSync('dist/.gitkeep', '') },
  ],
  server: { proxy: { '/api': 'http://localhost:8080' } },
})
