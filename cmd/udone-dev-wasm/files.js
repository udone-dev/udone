// The files of an app, in memory, as the part of Node's fs that Go reads by.
// Nothing is written through it: wasm_exec.js refuses what is not here.

const O_DIRECTORY = 0o200000;

const failed = (code) => Object.assign(new Error(code), { code });

/** The path without its . and .. parts, and with no slash at the end. */
function clean(path) {
  const parts = [];
  for (const part of path.split("/")) {
    if (part === "..") parts.pop();
    else if (part !== "" && part !== ".") parts.push(part);
  }
  return `/${parts.join("/")}`;
}

export class Files {
  #nodes = new Map([["/", { modified: 0 }]]); // by absolute path; a directory has no content
  #open = new Map();
  #inodes = 0;
  #modified = 0;
  #lastDescriptor = 2; // after stdin, stdout and stderr

  /** Writes a file, or removes it if content is null. */
  write(path, content) {
    if (content === null) {
      this.#nodes.delete(path);
      return;
    }
    // Later each time: udone dev tells a change by it.
    const modified = (this.#modified = Math.max(Date.now(), this.#modified + 1));
    for (let i = path.indexOf("/", 1); i > 0; i = path.indexOf("/", i + 1)) {
      const directory = path.slice(0, i);
      if (!this.#nodes.has(directory)) this.#nodes.set(directory, { inode: ++this.#inodes, modified });
    }
    const inode = this.#nodes.get(path)?.inode ?? ++this.#inodes;
    this.#nodes.set(path, { inode, modified, content });
  }

  /** The functions of fs, which answer by a callback. */
  get fs() {
    const answer = (work) => (...args) => {
      const callback = args.pop();
      let result;
      try {
        result = work(...args);
      } catch (error) {
        callback(error);
        return;
      }
      callback(null, result);
    };
    const stat = answer((path) => this.#stat(this.#find(path)));
    return {
      constants: { O_WRONLY: 1, O_RDWR: 2, O_CREAT: 0o100, O_EXCL: 0o200, O_TRUNC: 0o1000, O_APPEND: 0o2000, O_DIRECTORY },
      open: answer((path, flags) => {
        const node = this.#find(path);
        if (flags & O_DIRECTORY && node.content !== undefined) throw failed("ENOTDIR");
        this.#open.set(++this.#lastDescriptor, { node, at: 0 });
        return this.#lastDescriptor;
      }),
      close: answer((descriptor) => void this.#open.delete(descriptor)),
      read: answer((descriptor, buffer, offset, length, position) => {
        const file = this.#open.get(descriptor);
        if (file.node.content === undefined) throw failed("EISDIR");
        const from = position ?? file.at;
        const part = file.node.content.subarray(from, from + length);
        buffer.set(part, offset);
        if (position === null) file.at += part.length;
        return part.length;
      }),
      fstat: answer((descriptor) => this.#stat(this.#open.get(descriptor).node)),
      stat,
      lstat: stat,
      readdir: answer((path) => {
        this.#find(path);
        const below = `${clean(path)}/`.replace("//", "/");
        return [...this.#nodes.keys()]
          .filter((name) => name.length > below.length && name.startsWith(below))
          .map((name) => name.slice(below.length))
          .filter((name) => !name.includes("/"));
      }),
    };
  }

  #find(path) {
    const node = this.#nodes.get(clean(path));
    if (!node) throw failed("ENOENT");
    return node;
  }

  #stat({ inode = 0, modified, content }) {
    const directory = content === undefined;
    return {
      dev: 1, ino: inode, mode: directory ? 0o40755 : 0o100644, nlink: 1, uid: 0, gid: 0, rdev: 0,
      size: directory ? 0 : content.length, blksize: 4096, blocks: 0,
      atimeMs: modified, mtimeMs: modified, ctimeMs: modified,
      isDirectory: () => directory,
    };
  }
}
