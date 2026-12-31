import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  /* config options here */
  cacheComponents: true,
  partialPrefetching: true,
  experimental: {
    optimizePackageImports: [
      "@phosphor-icons/react",
      "lucide-react",
      "@base-ui/react",
    ],
  },
  turbopack: {
    rules: {
      "*.css": {
        loaders: [
          "./scripts/appearance-loader.mjs",
          { loader: "@tailwindcss/turbopack", options: { optimize: false } },
        ],
        as: "*.css",
      },
    },
  },
};

export default nextConfig;
