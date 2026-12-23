"use client";

import { createElement, type ComponentType, type SVGProps } from "react";
import {
  File as PhosphorFile,
  Folder as PhosphorFolder,
  FolderOpen as PhosphorFolderOpen,
} from "@phosphor-icons/react";
import {
  BracketsBlue,
  BracketsOrange,
  BracketsYellow,
  Bun,
  CLang,
  Cplus,
  Csharp,
  Csv,
  Database,
  Docker,
  Eslint,
  Gear,
  Git,
  Github,
  Go,
  GoMod,
  Ignore,
  Image,
  Java,
  Js,
  Kotlin,
  License,
  Lock,
  Markdown,
  MDX,
  Next,
  Node,
  PDF,
  PHP,
  Prettier,
  Python,
  Reactjs,
  Reactts,
  Ruby,
  Rust,
  Sass,
  Shell,
  SVG,
  Text,
  Tsconfig,
  TypeScript,
  Vite,
  XML,
  Yaml,
  Zip,
} from "@react-symbols/icons/files";
import {
  FolderApp,
  FolderAssets,
  FolderAuth,
  FolderBuild,
  FolderComponents,
  FolderConfig,
  FolderDatabase,
  FolderDocker,
  FolderDocuments,
  FolderGithub,
  FolderGo,
  FolderHooks,
  FolderImages,
  FolderLayout,
  FolderModels,
  FolderModules,
  FolderNext,
  FolderNodeModules,
  FolderProviders,
  FolderServices,
  FolderShared,
  FolderSrc,
  FolderUtils,
  FolderVSCode,
} from "@react-symbols/icons/folders";
import { cn } from "@/lib/utils";

type SvgIcon = ComponentType<SVGProps<SVGSVGElement>>;

const EXACT_FILES: Record<string, SvgIcon> = {
  dockerfile: Docker,
  ".dockerignore": Docker,
  ".gitignore": Ignore,
  ".gitattributes": Git,
  ".gitmodules": Git,
  "go.mod": GoMod,
  "go.sum": GoMod,
  makefile: Gear,
  "readme.md": Markdown,
  license: License,
  "license.md": License,
  "license.txt": License,
  "package.json": Node,
  "bun.lock": Bun,
  "bun.lockb": Bun,
  "tsconfig.json": Tsconfig,
  "compose.yml": Docker,
  "compose.yaml": Docker,
  "docker-compose.yml": Docker,
  "docker-compose.yaml": Docker,
  ".golangci.yml": Go,
  ".golangci.yaml": Go,
  "requirements.txt": Python,
  "pyproject.toml": Python,
  "cargo.toml": Rust,
  "cargo.lock": Lock,
  "package-lock.json": Lock,
  "yarn.lock": Lock,
  "pnpm-lock.yaml": Lock,
  ".prettierrc": Prettier,
  ".prettierrc.json": Prettier,
  "codeowners": Github,
};

const EXT_FILES: Record<string, SvgIcon> = {
  go: Go,
  py: Python,
  pyi: Python,
  ts: TypeScript,
  mts: TypeScript,
  cts: TypeScript,
  tsx: Reactts,
  js: Js,
  mjs: Js,
  cjs: Js,
  jsx: Reactjs,
  json: BracketsYellow,
  jsonc: BracketsYellow,
  yaml: Yaml,
  yml: Yaml,
  toml: Gear,
  ini: Gear,
  conf: Gear,
  cfg: Gear,
  md: Markdown,
  mdx: MDX,
  css: BracketsBlue,
  scss: Sass,
  sass: Sass,
  html: BracketsOrange,
  htm: BracketsOrange,
  xml: XML,
  svg: SVG,
  sh: Shell,
  bash: Shell,
  zsh: Shell,
  fish: Shell,
  sql: Database,
  db: Database,
  sqlite: Database,
  c: CLang,
  h: CLang,
  cpp: Cplus,
  cc: Cplus,
  cxx: Cplus,
  hpp: Cplus,
  cs: Csharp,
  rs: Rust,
  java: Java,
  kt: Kotlin,
  kts: Kotlin,
  php: PHP,
  rb: Ruby,
  txt: Text,
  log: Text,
  csv: Csv,
  lock: Lock,
  png: Image,
  jpg: Image,
  jpeg: Image,
  webp: Image,
  gif: Image,
  ico: Image,
  pdf: PDF,
  zip: Zip,
  tar: Zip,
  gz: Zip,
  tgz: Zip,
  bz2: Zip,
  xz: Zip,
};

const NAMED_FOLDERS: Record<string, SvgIcon> = {
  src: FolderSrc,
  cmd: FolderGo,
  pkg: FolderGo,
  internal: FolderGo,
  app: FolderApp,
  assets: FolderAssets,
  auth: FolderAuth,
  build: FolderBuild,
  dist: FolderBuild,
  components: FolderComponents,
  config: FolderConfig,
  configs: FolderConfig,
  db: FolderDatabase,
  database: FolderDatabase,
  data: FolderDatabase,
  migrations: FolderDatabase,
  docker: FolderDocker,
  docs: FolderDocuments,
  doc: FolderDocuments,
  ".github": FolderGithub,
  hooks: FolderHooks,
  images: FolderImages,
  img: FolderImages,
  layout: FolderLayout,
  models: FolderModels,
  modules: FolderModules,
  ".next": FolderNext,
  node_modules: FolderNodeModules,
  providers: FolderProviders,
  services: FolderServices,
  shared: FolderShared,
  utils: FolderUtils,
  lib: FolderUtils,
  ".vscode": FolderVSCode,
};

function resolveFileIcon(name: string): SvgIcon | null {
  const base = (name.split("/").pop() ?? name).toLowerCase();
  if (!base) return null;
  if (Object.hasOwn(EXACT_FILES, base)) return EXACT_FILES[base];
  if (base.startsWith(".env")) return Gear;
  if (base.startsWith("next.config.")) return Next;
  if (base.startsWith("vite.config.")) return Vite;
  if (base.startsWith(".eslintrc") || base.startsWith("eslint.config.")) {
    return Eslint;
  }
  if (base.startsWith("prettier.config.")) return Prettier;
  if (base.startsWith("dockerfile.")) return Docker;
  const dot = base.lastIndexOf(".");
  if (dot > 0 && dot < base.length - 1) {
    const ext = base.slice(dot + 1);
    if (Object.hasOwn(EXT_FILES, ext)) return EXT_FILES[ext];
  }
  return null;
}

export function resolveFolderIcon(name: string): SvgIcon | null {
  const base = (name.split("/").pop() ?? name).toLowerCase();
  return Object.hasOwn(NAMED_FOLDERS, base) ? NAMED_FOLDERS[base] : null;
}

export { resolveFileIcon };

export function FileIcon({
  name,
  className,
}: {
  name: string;
  className?: string;
}) {
  const Icon = resolveFileIcon(name);
  if (!Icon) {
    return (
      <PhosphorFile
        aria-hidden="true"
        className={cn("size-4 shrink-0 text-muted-foreground", className)}
      />
    );
  }
  return createElement(Icon, {
    "aria-hidden": true,
    className: cn("size-4 shrink-0", className),
  });
}

export function FolderIcon({
  name,
  open = false,
  className,
}: {
  name: string;
  open?: boolean;
  className?: string;
}) {
  if (!open) {
    const Named = resolveFolderIcon(name);
    if (Named) {
      return createElement(Named, {
        "aria-hidden": true,
        className: cn("size-4 shrink-0", className),
      });
    }
    return (
      <PhosphorFolder
        aria-hidden="true"
        className={cn("size-4 shrink-0 text-muted-foreground", className)}
      />
    );
  }
  return (
    <PhosphorFolderOpen
      aria-hidden="true"
      className={cn("size-4 shrink-0 text-muted-foreground", className)}
    />
  );
}
