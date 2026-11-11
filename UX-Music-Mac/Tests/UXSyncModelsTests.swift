import AppKit
import CoreImage
import Foundation
import Testing
@testable import UX_Music

struct UXSyncModelsTests {
    @Test func theLANStatusDecodesGoJSON() throws {
        let data = Data(#"{"listening":true,"port":8766,"preferredPort":8765,"hopped":true,"error":"","address":"http://192.168.0.5:8766"}"#.utf8)
        let status = try JSONDecoder().decode(LANServerStatus.self, from: data)
        #expect(status == LANServerStatus(listening: true, port: 8766, preferredPort: 8765, hopped: true, error: "", address: "http://192.168.0.5:8766"))
    }

    @Test func theLANStatusEventCarriesItsPayload() throws {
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
