import {defineConfig} from 'vite'
import react from '@vitejs/plugin-react'

// UI of the Android app. It is written to the app's assets, which go
// into the APK and are served from https://appassets.androidplatform.net.
export default defineConfig({
  plugins: [react()],
  base: './',
  build: {
    outDir: '../android/app/src/main/assets/www',
    emptyOutDir: true,
    target: 'chrome87',
    rollupOptions: {input: 'mobile.html'},
  },
})
