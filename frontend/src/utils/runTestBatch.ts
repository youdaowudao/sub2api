// Each caller records its own terminal result, including request failures.
export async function runTestBatch<T>(
  items: readonly T[],
  concurrency: number,
  shouldStop: () => boolean,
  test: (item: T) => Promise<void>
): Promise<void> {
  let next = 0
  async function consume() {
    while (!shouldStop() && next < items.length) {
      const item = items[next++]
      await test(item)
    }
  }

  await Promise.all(Array.from({ length: Math.min(concurrency, items.length) }, () => consume()))
}
