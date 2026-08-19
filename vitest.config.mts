import { defineConfig } from 'vitest/config';
import tsconfigPaths from 'vite-tsconfig-paths';

export default defineConfig({
  // Resolves the @config/@modules/@services/… aliases from tsconfig.json, so
  // tests import exactly what the application imports.
  plugins: [tsconfigPaths()],
  test: {
    environment: 'node',
    globals: true,
    include: ['src/**/*.test.ts', 'src/**/*.spec.ts'],
    globalSetup: ['src/__tests__/global-setup.ts'],
    setupFiles: ['src/__tests__/setup.ts'],
    // Integration suites start an in-memory MongoDB, which can be slow on a
    // cold first run while the binary is downloaded.
    testTimeout: 30_000,
    hookTimeout: 60_000,
    // Each file gets its own process: modules that hold connections or parse
    // configuration at import time must not leak between suites.
    isolate: true,
    coverage: {
      provider: 'v8',
      reporter: ['text', 'html', 'lcov'],
      reportsDirectory: 'coverage',
      include: ['src/**/*.ts'],
      exclude: [
        'src/**/*.test.ts',
        'src/__tests__/**',
        'src/**/index.ts',
        'src/types/**',
        // Process entry points are covered by running the app, not by unit tests.
        'src/index.ts',
        'src/worker.ts',
      ],
    },
  },
});
