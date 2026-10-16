import Foundation
import Testing
@testable import UX_Music

/// Mirrors `visualizer.test.ts` (same input frames, same expectations).
struct VisualiserMappingTests {
    private let sampleRate = 44_100.0
    private let fftSize = 512.0

    private func silence() -> [UInt8] { [UInt8](repeating: 0, count: 256) }
    private func broadband(_ value: UInt8) -> [UInt8] { [UInt8](repeating: value, count: 256) }
    private func frame(_ data: [UInt8], _ state: inout VisualiserMapping.State, dt: Double = 16.7) -> [Double] {
        VisualiserMapping.heights(data: data, sampleRate: sampleRate, fftSize: fftSize, state: &state, dtMs: dt)
    }
    private func frames(_ count: Int, _ data: [UInt8], _ state: inout VisualiserMapping.State) -> [Double] {
        var heights = state.lastHeights
        for _ in 0..<count { heights = frame(data, &state) }
        return heights
    }

    @Test func aFreshStateStartsAtTheFloor() {
        let state = VisualiserMapping.State()
        #expect(state.lastHeights == [Double](repeating: 4, count: 6))
        #expect(state.envelope == [Double](repeating: 0.25, count: 6))
    }

    @Test func silenceMapsToTheMinimumHeight() {
        var state = VisualiserMapping.State()
        for height in frame(silence(), &state) { #expect(abs(height - 4) < 1e-5) }
    }

    @Test func silenceNeverInflatesTheEnvelope() {
        var state = VisualiserMapping.State()
        _ = frame(broadband(255), &state)
        let heights = frames(300, silence(), &state)
        for height in heights { #expect(abs(height - 4) < 0.1) }
    }

    @Test func attackIsFasterThanRelease() {
        var state = VisualiserMapping.State()
        let loud = frame(broadband(255), &state)
        for height in loud { #expect(height > 4) }
        let afterOne = frame(silence(), &state)
        for (index, height) in afterOne.enumerated() {
            #expect(height < loud[index])
            #expect(height > 4)
        }
        let settled = frames(60, silence(), &state)
        for height in settled { #expect(height < 4.05) }

        var rising = VisualiserMapping.State()
        let riseDelta = frame(broadband(255), &rising)[0] - 4
        var falling = VisualiserMapping.State()
        falling.lastHeights = [Double](repeating: 20, count: 6)
        falling.envelope = [Double](repeating: 1, count: 6)
        let fallDelta = 20 - frame(silence(), &falling)[0]
        #expect(riseDelta > fallDelta)
    }

    @Test func trebleOnlyEnergyMovesOnlyTheLastBars() {
        var data = silence()
        let binWidth = sampleRate / fftSize
        for bin in data.indices where Double(bin) * binWidth >= 9000 && Double(bin) * binWidth < 16000 { data[bin] = 255 }
        var state = VisualiserMapping.State()
        let heights = frame(data, &state)
        for index in 0..<3 { #expect(abs(heights[index] - 4) < 1e-5) }
        #expect(heights[5] > 4)
    }

    @Test func aModerateFrameAfterALoudOneMapsLower() {
        var state = VisualiserMapping.State()
        let loud = frame(broadband(255), &state)
        _ = frames(30, broadband(255), &state)
        let settledLoud = frame(broadband(255), &state)
        let moderate = frame(broadband(190), &state)
        #expect(loud[0] > 4)
        for (index, height) in moderate.enumerated() { #expect(height < settledLoud[index]) }
    }

    @Test func theEnvelopeRecoversAfterALongQuietStretch() {
        var state = VisualiserMapping.State()
        _ = frames(60, broadband(255), &state)
        let suppressed = frame(broadband(190), &state)

        var recovering = VisualiserMapping.State()
        _ = frames(60, broadband(255), &recovering)
        _ = frame(broadband(190), &recovering, dt: 12_000) // three half-lives of envelope decay
        let recovered = frames(30, broadband(190), &recovering)
        for (index, height) in recovered.enumerated() { #expect(height > suppressed[index]) }
    }

    @Test func sustainedLoudInputStaysClearlyBelowTheCeiling() {
        var state = VisualiserMapping.State()
        for height in frames(200, broadband(255), &state) { #expect(height < 17) }
    }

    @Test func aSuddenOnsetAfterQuietStillSpikesNearTheCeiling() {
        var state = VisualiserMapping.State()
        _ = frames(100, silence(), &state)
        for height in frames(5, broadband(255), &state) { #expect(height > 18) }
    }

    @Test func heightsStayWithinTheBarRange() {
        var state = VisualiserMapping.State()
        for value in [UInt8](arrayLiteral: 0, 255, 128, 255, 10, 200) {
            for height in frame(broadband(value), &state) { #expect(height >= 4 && height <= 20) }
        }
    }

    @Test func goSendsTheFrequencyBytesAsBase64() throws {
        let bytes = try CoreEnvelope.decode(Data.self, from: Data(#"{"apiVersion":1,"result":"AAH/gA=="}"#.utf8))
        #expect([UInt8](bytes) == [0, 1, 255, 128])
        #expect(try CoreEnvelope.decode(Data.self, from: Data(#"{"apiVersion":1,"result":""}"#.utf8)).isEmpty)
    }
}
