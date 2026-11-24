import Foundation
import Testing
@testable import UX_Music

/// The host clock is published about once a second (and on every state change), so the position shown
/// between two publications is the last one advanced by the time since it was observed.
struct ClockInterpolationTests {
    private let observed: Int64 = 5_000_000_000

    @Test func aPlayingClockAdvancesWithTheTimeSinceItWasObserved() {
        let clock = ClockSample(position: 30, rate: 1, generation: 1, observedAtUnixNanos: observed)
        #expect(clock.position(atUnixNanos: observed + 2_500_000_000) == 32.5)
    }

    @Test func theRateScalesTheAdvance() {
        let clock = ClockSample(position: 30, rate: 2, generation: 1, observedAtUnixNanos: observed)
        #expect(clock.position(atUnixNanos: observed + 1_000_000_000) == 32)
    }

    @Test func aPausedClockStandsStill() {
        let clock = ClockSample(position: 30, rate: 0, generation: 1, observedAtUnixNanos: observed)
        #expect(clock.position(atUnixNanos: observed + 9_000_000_000) == 30)
    }

    @Test func aClockObservedInTheFutureIsNotRewound() {
        let clock = ClockSample(position: 30, rate: 1, generation: 1, observedAtUnixNanos: observed)
        #expect(clock.position(atUnixNanos: observed - 1_000_000_000) == 30)
    }
}

struct NativeFFTTests {
    @Test func binsAreScaledFromUnitFloatsToBytes() {
        #expect(NativeFFT.bytes(from: [0, 0.5, 1]) == [0, 128, 255])
    }

    @Test func outOfRangeAndNonFiniteBinsAreClamped() {
        #expect(NativeFFT.bytes(from: [-1, 1.5, .nan, .infinity]) == [0, 255, 0, 255])
    }
}

struct NativeBufferTests {
    private let tooSmall: Int32 = -6

    @Test func aBufferThatFitsIsReadInOneCall() {
        var calls = 0
        let data = NativeBuffer.read(initialCapacity: 64) { buffer in
            calls += 1
            let payload = Array(#"{"app":"wails"}"#.utf8)
            payload.withUnsafeBufferPointer { source in
                buffer.pointee.data.update(from: source.baseAddress!, count: payload.count)
            }
            buffer.pointee.length = UInt64(payload.count)
            return 0
        }
        #expect(calls == 1)
        #expect(data.map { String(decoding: $0, as: UTF8.self) } == #"{"app":"wails"}"#)
    }

    @Test func aBufferThatIsTooSmallIsRetriedOnceWithTheRequiredCapacity() {
        var capacities: [UInt64] = []
        let data = NativeBuffer.read(initialCapacity: 4) { buffer in
            capacities.append(buffer.pointee.capacity)
            let payload = Array("0123456789".utf8)
            buffer.pointee.length = UInt64(payload.count)
            guard buffer.pointee.capacity >= UInt64(payload.count) else { return tooSmall }
            payload.withUnsafeBufferPointer { source in
                buffer.pointee.data.update(from: source.baseAddress!, count: payload.count)
            }
            return 0
        }
        #expect(capacities == [4, 10])
        #expect(data.map { String(decoding: $0, as: UTF8.self) } == "0123456789")
    }

    @Test func aFailureReadsAsNothing() {
        #expect(NativeBuffer.read(initialCapacity: 8) { _ in 1 } == nil)
    }

    @Test func anImpossibleRequiredCapacityReadsAsNothing() {
        // A corrupt core answer asking for a capacity that does not fit an `Int` must not trap.
        #expect(NativeBuffer.read(initialCapacity: 8) { buffer in
            buffer.pointee.length = UInt64.max
            return tooSmall
        } == nil)
    }

    @Test func aRequiredCapacityThatDoesNotGrowReadsAsNothing() {
        #expect(NativeBuffer.read(initialCapacity: 8) { buffer in
            buffer.pointee.length = 4
            return tooSmall
        } == nil)
    }

    @Test func theLockHolderRecordIsTheJSONOrNothing() {
        #expect(NativeLockHolder.json(from: Data(#"{"app":"wails","mode":"gui","pid":7}"#.utf8)) == #"{"app":"wails","mode":"gui","pid":7}"#)
        #expect(NativeLockHolder.json(from: Data("null".utf8)) == nil)
        #expect(NativeLockHolder.json(from: Data()) == nil)
        #expect(NativeLockHolder.json(from: nil) == nil)
    }

    @Test func theLockHolderRecordIgnoresSurroundingWhitespace() {
        #expect(NativeLockHolder.json(from: Data("null\n".utf8)) == nil)
        #expect(NativeLockHolder.json(from: Data(" null ".utf8)) == nil)
        #expect(NativeLockHolder.json(from: Data("{\"app\":\"wails\"}\n".utf8)) == "{\"app\":\"wails\"}")
    }
}
