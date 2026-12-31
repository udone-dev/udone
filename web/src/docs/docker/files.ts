// CI builds and runs these (docker/test), with the versions they name;
// node.Dockerfile is only there to compare with.
const files = import.meta.glob("/src/docs/docker/*", {
  query: "?raw",
  import: "default",
  eager: true,
});

export const nginx = files["/src/docs/docker/nginx.conf"]!.trim();

export const dockerfile = (name: "site" | "web" | "go" | "node"): string =>
  files[`/src/docs/docker/${name}.Dockerfile`]!.trim();
