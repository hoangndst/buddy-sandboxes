export function shortSandboxImage(image: string) {
  const last = image.split("/").pop() || image;
  return last.replace(/^buddy-sandboxes-/, "");
}
