// One instance per store and request lifecycle. Advancing invalidates every
// older response, including requests still pending during cleanup or navigation.
export function createRequestEpoch() {
  let current = 0
  return {
    advance: () => ++current,
    isCurrent: (epoch: number) => epoch === current,
  }
}
