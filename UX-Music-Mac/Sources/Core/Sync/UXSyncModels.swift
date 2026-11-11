import AppKit
import CoreImage
import Foundation

/// `GetLANServerStatus` / `lan-server-status`.
struct LANServerStatus: Codable, Equatable, Sendable {
    var listening: Bool
    var port: Int
    var preferredPort: Int
    var hopped: Bool
    var error: String
    var address: String
}

/// Draws the pairing QR from the `pairingUri` that Go builds in `createPairingInvitation`. Swift only renders
/// it; the payload itself is never assembled on this side.
enum PairingQR {
    static func image(for payload: String) -> NSImage? {
        guard let filter = CIFilter(name: "CIQRCodeGenerator") else { return nil }
        filter.setValue(Data(payload.utf8), forKey: "inputMessage")
        filter.setValue("M", forKey: "inputCorrectionLevel")
        guard let output = filter.outputImage else { return nil }
        let scaled = output.transformed(by: CGAffineTransform(scaleX: 8, y: 8))
        let representation = NSCIImageRep(ciImage: scaled)
        let image = NSImage(size: representation.size)
        image.addRepresentation(representation)
        return image
    }
}
