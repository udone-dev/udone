declare module "udone:test" {
	/** What a test or a step receives. */
	export interface TestContext {
		/** The name of the test or step. */
		readonly name: string;
		/** The URL of the page the test runs in. */
		readonly origin: string;
		/** The test or step this step is in. */
		readonly parent?: TestContext;
		/** Runs a step of the test and resolves to whether it passed. A step that fails fails the test. */
		step(definition: TestStepDefinition): Promise<boolean>;
		step(name: string, fn: (t: TestContext) => void | Promise<void>): Promise<boolean>;
		step(fn: (t: TestContext) => void | Promise<void>): Promise<boolean>;
	}

	export interface TestStepDefinition {
		name: string;
		fn: (t: TestContext) => void | Promise<void>;
		/** Skips the step. */
		ignore?: boolean;
	}

	export interface TestDefinition {
		name: string;
		fn: (t: TestContext) => void | Promise<void>;
		/** Skips the test. */
		ignore?: boolean;
		/** Runs only the tests that have it, and fails the run, so that it is not committed. */
		only?: boolean;
		/** false: the file does not wait for the timeouts the test started. */
		sanitizeOps?: boolean;
		// What Deno.test also takes, so that a definition moves unchanged; udone test ignores them.
		permissions?: unknown;
		sanitizeResources?: boolean;
		sanitizeExit?: boolean;
	}

	/** Registers a test, as Deno.test does. udone test runs it in a browser page. */
	export function test(definition: TestDefinition): void;
	export function test(name: string, fn: (t: TestContext) => void | Promise<void>): void;
	export function test(fn: (t: TestContext) => void | Promise<void>): void;
	export function test(
		name: string,
		options: Omit<TestDefinition, "name" | "fn">,
		fn: (t: TestContext) => void | Promise<void>,
	): void;
	export function test(options: Omit<TestDefinition, "fn">, fn: (t: TestContext) => void | Promise<void>): void;
	export function test(
		options: Omit<TestDefinition, "fn" | "name">,
		fn: (t: TestContext) => void | Promise<void>,
	): void;

	/** What a benchmark's function receives. */
	export interface BenchContext {
		/** Starts the part of the call that is timed; the rest, as setup, is not. */
		start(): void;
		/** Ends the part of the call that is timed. */
		end(): void;
	}

	export interface BenchDefinition {
		name: string;
		fn: (b: BenchContext) => void | Promise<void>;
		/** Compares the benchmarks of a group: "x faster than" the baseline, or the fastest. */
		group?: string;
		/** The benchmark of its group the others are compared with. */
		baseline?: boolean;
		/** Skips the benchmark. */
		ignore?: boolean;
		/** Runs only the benchmarks that have it, and fails the run, so that it is not committed. */
		only?: boolean;
		// What Deno.bench also takes, so that a definition moves unchanged; udone test ignores them.
		permissions?: unknown;
		warmup?: number;
		n?: number;
	}

	/** Registers a benchmark, as Deno.bench does, in a test file. udone test -bench runs it in a browser page; udone test alone does not. */
	export function bench(definition: BenchDefinition): void;
	export function bench(name: string, fn: (b: BenchContext) => void | Promise<void>): void;
	export function bench(fn: (b: BenchContext) => void | Promise<void>): void;
	export function bench(
		name: string,
		options: Omit<BenchDefinition, "name" | "fn">,
		fn: (b: BenchContext) => void | Promise<void>,
	): void;
	export function bench(options: Omit<BenchDefinition, "fn">, fn: (b: BenchContext) => void | Promise<void>): void;
	export function bench(
		options: Omit<BenchDefinition, "fn" | "name">,
		fn: (b: BenchContext) => void | Promise<void>,
	): void;
}
