import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  // Docker用のminimalなstandalone出力（.next/standalone）を生成する。
  output: "standalone",
};

export default nextConfig;
