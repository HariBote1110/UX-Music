import AppKit
import CoreImage
import Foundation
import Testing
@testable import UX_Music

/// Parses a literal into the loose `JSONValue` the bridge hands to the normalisers.
func jsonValue(_ literal: String) -> JSONValue {
    (try? JSONDecoder().decode(JSONValue.self, from: Data(literal.utf8))) ?? .null
}

struct UXSyncModelsTests {
    @Test func peersKeepOnlyEntriesWithAnIdAndNameAndTrimTheStrings() {
        let peers = UXSync.peers(from: jsonValue("""
        [{"deviceId":" a ","displayName":" Mac mini ","host":"192.168.0.2","hosts":["192.168.0.3"," "],"port":8765,"roles":["desktop"," "],"reachableBaseUrl":"http://192.168.0.2:8765","paired":true},
         {"deviceId":"","displayName":"nameless id"},
         {"deviceId":"b","displayName":""},
         "junk", null]
        """))
        #expect(peers.count == 1)
        #expect(peers[0].deviceId == "a")
        #expect(peers[0].displayName == "Mac mini")
        #expect(peers[0].host == "192.168.0.2")
        #expect(peers[0].hosts == ["192.168.0.2", "192.168.0.3"]) // the host is put first, blank entries dropped
        #expect(peers[0].port == 8765)
        #expect(peers[0].roles == ["desktop"])
        #expect(peers[0].reachableBaseUrl == "http://192.168.0.2:8765")
        #expect(peers[0].paired)
    }

    @Test func aPeerWithoutOptionalFieldsIsUnpairedWithNoHost() {
        let peer = UXSync.peers(from: jsonValue(#"[{"deviceId":"a","displayName":"A","hosts":null,"port":"x"}]"#)).first
        #expect(peer?.host == nil)
        #expect(peer?.hosts == [])
        #expect(peer?.port == nil)
        #expect(peer?.reachableBaseUrl == nil)
        #expect(peer?.paired == false)
    }

    @Test func nonArraysGiveNoPeersOrDevices() {
        #expect(UXSync.peers(from: .null).isEmpty)
        #expect(UXSync.peers(from: jsonValue("{}")).isEmpty)
        #expect(UXSync.devices(from: jsonValue("3")).isEmpty)
    }

    @Test func devicesFallBackToTheIdAsTheNameAndNeedAnId() {
        let devices = UXSync.devices(from: jsonValue("""
        [{"deviceId":"d1","displayName":"","baseUrl":"http://h:1","roles":["mobile"],"paired":true},{"deviceId":"d2","paired":"yes"},{"displayName":"x"}]
        """))
        #expect(devices.map(\.deviceId) == ["d1", "d2"])
        #expect(devices[0].displayName == "d1")
        #expect(devices[0].baseUrl == "http://h:1")
        #expect(devices[0].roles == ["mobile"])
        #expect(devices[0].paired)
        #expect(devices[1].baseUrl == nil)
        #expect(!devices[1].paired) // only a literal true counts
    }

    @Test func pairingStartNeedsEveryIdentifyingField() throws {
        let full = #"{"baseUrl":"http://h:1","sessionId":"s","localDeviceId":"l","remoteDeviceId":"r","remoteDisplayName":"R","code":"123456","expiresAt":"2026-10-24T00:00:00Z"}"#
        let started = try #require(UXSync.pairingStart(from: jsonValue(full)))
        #expect(started.code == "123456")
        #expect(started.remoteDisplayName == "R")
        #expect(UXSync.pairingStart(from: jsonValue(#"{"baseUrl":"http://h:1","sessionId":"s","localDeviceId":"l","remoteDeviceId":"r"}"#)) == nil) // no code
        #expect(UXSync.pairingStart(from: .null) == nil)
    }

    @Test func confirmationSucceedsOnlyWhenTheTokenWasSaved() throws {
        let ok = try UXSync.confirmedPairing(from: jsonValue(#"{"remoteDeviceId":"r","remoteDisplayName":"R","tokenSaved":true}"#))
        #expect(ok.remoteDisplayName == "R")
        #expect(throws: UXSyncError.self) { try UXSync.confirmedPairing(from: jsonValue(#"{"remoteDeviceId":"r","tokenSaved":false}"#)) }
        #expect(throws: UXSyncError.self) { try UXSync.confirmedPairing(from: jsonValue(#"{"tokenSaved":true}"#)) }
    }

    @Test func pullAndPushResultsCountDownTheNumbers() throws {
        let pull = try #require(UXSync.pullResult(from: jsonValue("""
        {"remoteDeviceId":"r","remoteDisplayName":"R","downloaded":3.9,"skipped":-1,"failed":"2","importedPaths":["/a"," "],"errors":["e"]}
        """)))
        #expect(pull.downloaded == 3)
        #expect(pull.skipped == 0)
        #expect(pull.failed == 0)
        #expect(pull.importedPaths == ["/a"])
        #expect(pull.errors == ["e"])
        #expect(UXSync.pullResult(from: jsonValue(#"{"downloaded":1}"#)) == nil) // no remote id

        let push = try #require(UXSync.pushResult(from: jsonValue(#"{"remoteDeviceId":"r","transferred":4,"skipped":1,"failed":0}"#)))
        #expect(push.transferred == 4)
        #expect(push.encodingMode == "original") // absent mode reads as the original
        #expect(push.errors.isEmpty)
    }

    @Test func transferProgressNeedsADirectionAndStage() throws {
        let progress = try #require(UXSync.transferProgress(from: jsonValue("""
        {"direction":"pull","stage":"downloading","trackId":"t","title":"T","fileName":"t.flac","current":2,"total":5,"bytesDone":1048576,"bytesTotal":4194304,"bytesPerSecond":524288.5,"encodingMode":"mp3_320"}
        """)))
        #expect(progress.current == 2)
        #expect(progress.bytesTotal == 4_194_304)
        #expect(progress.bytesPerSecond == 524_288.5)
        #expect(progress.encodingMode == "mp3_320")
        #expect(UXSync.transferProgress(from: jsonValue(#"{"direction":"pull"}"#)) == nil)
        #expect(UXSync.transferProgress(from: jsonValue(#"{"direction":"push","stage":"done","bytesPerSecond":-3}"#))?.bytesPerSecond == 0)
    }

    @Test func autoResultReadsEveryCounterAndTheFlag() throws {
        let result = try #require(UXSync.autoResult(from: jsonValue("""
        {"checkedDevices":2,"syncedDevices":1,"failedDevices":1,"pushedPlayEvents":3,"syncedArtwork":4,"pulledTracks":5,"skippedTracks":6,"paused":true,"pauseReason":"free-space-below-limit"}
        """)))
        #expect(result == SyncAutoResult(checkedDevices: 2, syncedDevices: 1, failedDevices: 1, pushedPlayEvents: 3, syncedArtwork: 4,
                                         pulledTracks: 5, skippedTracks: 6, paused: true, pauseReason: "free-space-below-limit"))
        #expect(UXSync.autoResult(from: jsonValue("[]")) == nil)
        #expect(UXSync.autoResult(from: .null) == nil)
    }

    @Test func theLANStatusDecodesGoJSON() throws {
        let data = Data(#"{"listening":true,"port":8766,"preferredPort":8765,"hopped":true,"error":"","address":"http://192.168.0.5:8766"}"#.utf8)
        let status = try JSONDecoder().decode(LANServerStatus.self, from: data)
        #expect(status == LANServerStatus(listening: true, port: 8766, preferredPort: 8765, hopped: true, error: "", address: "http://192.168.0.5:8766"))
    }

    @Test func theAutoResultEventCarriesItsPayload() throws {
        let event = CoreEvent(name: "ux-sync-auto-result", data: Data(#"{"checkedDevices":1,"pulledTracks":2}"#.utf8))
        #expect(event.syncAutoResult()?.pulledTracks == 2)
        #expect(CoreEvent(name: "other", data: Data(#"{"checkedDevices":1}"#.utf8)).syncAutoResult() == nil)
        let progress = CoreEvent(name: "ux-sync-transfer-progress", data: Data(#"{"direction":"push","stage":"uploading"}"#.utf8))
        #expect(progress.syncTransferProgress()?.stage == "uploading")
        let lan = CoreEvent(name: "lan-server-status", data: Data(#"{"listening":false,"port":0,"preferredPort":8765,"hopped":false,"error":"busy","address":""}"#.utf8))
        #expect(lan.lanStatus()?.error == "busy")
    }

    @Test func thePairingQRDecodesBackToTheURIGoBuilt() throws {
        let uri = "uxmusic://pair?v=2&hosts=192.168.1.182%2C192.168.0.140&port=8765&invitation=invite_abc&secret=s3cret&spki=pin"
        let image = try #require(PairingQR.image(for: uri))
        let cgImage = try #require(image.cgImage(forProposedRect: nil, context: nil, hints: nil))
        let detector = try #require(CIDetector(ofType: CIDetectorTypeQRCode, context: nil, options: nil))
        let messages = detector.features(in: CIImage(cgImage: cgImage)).compactMap { ($0 as? CIQRCodeFeature)?.messageString }
        #expect(messages == [uri])
    }
}
