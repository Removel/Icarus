import { fileURLToPath } from 'node:url';
import { defineConfig, loadEnv } from 'vite';
import react from '@vitejs/plugin-react';
import semiPlugin from '@douyinfe/semi-vite-plugin';
import precompress from './precompress';
import { createUnifiedApi } from '../../server/unified.mjs';

export default defineConfig(({ mode }) => {
  const repoRoot = fileURLToPath(new URL('../../../../', import.meta.url));
  const env = loadEnv(mode, repoRoot, 'ICARUS_');
  return {
    plugins: [
      {
        name: 'icarus-unified-api',
        configureServer(server) {
          const api = createUnifiedApi(env);
          server.middlewares.use(api);
          server.httpServer?.on('upgrade', api.upgrade);
        },
      },
      react(),
      semiPlugin({ theme: '@semi-bot/semi-theme-universedesign' }),
      precompress(),
    ],
    base: './',
  };
});
