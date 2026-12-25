import type { NextConfig } from "next";

const config: NextConfig = {
  output: "export", // plain files, for GitHub Pages
  trailingSlash: true,
  basePath: process.env.BASE_PATH ?? "",
};

export default config;
