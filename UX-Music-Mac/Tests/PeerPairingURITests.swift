import Foundation
import Testing
@testable import UX_Music

/// The pairing URI a peer shows (`uxmusic://pair?v=2&…`), as Go builds it in `buildPairingURI`.
struct PeerPairingURITests {
    private let spki = "-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU"

    private func uri(_ query: String) -> String { "uxmusic://pair?\(query)" }

    @Test func aGoV2URIYieldsEveryField() throws {
        let parsed = try #require(PeerPairingURI.parse(uri("v=2&hosts=192.168.1.182%2C192.168.0.140&port=8765&invitation=invite_abc&secret=s3cret&spki=\(spki)")))
        #expect(parsed.hosts == ["192.168.1.182", "192.168.0.140"])
        #expect(parsed.port == 8765)
        #expect(parsed.invitationID == "invite_abc")
        #expect(parsed.secret == "s3cret")
        #expect(parsed.spkiFingerprint == spki)
    }

    @Test func theAddressesAreHostAndPortInTheGivenOrder() throws {
        let parsed = try #require(PeerPairingURI.parse(uri("v=2&hosts=192.168.1.182%2C192.168.0.140&port=8765&invitation=i&secret=s&spki=\(spki)")))
        #expect(parsed.addresses == ["192.168.1.182:8765", "192.168.0.140:8765"])
    }

    @Test func anIPv6HostIsBracketedInItsAddress() throws {
        let parsed = try #require(PeerPairingURI.parse(uri("v=2&hosts=fe80::1&port=8765&invitation=i&secret=s&spki=\(spki)")))
        #expect(parsed.addresses == ["[fe80::1]:8765"])
    }

    @Test func surroundingWhitespaceFromPasteIsIgnored() throws {
        let parsed = try #require(PeerPairingURI.parse("  \n\(uri("v=2&hosts=10.0.0.2&port=8765&invitation=i&secret=s&spki=\(spki)"))\n "))
        #expect(parsed.hosts == ["10.0.0.2"])
    }

    @Test func theLegacyFormWithoutAVersionIsRejected() {
        #expect(PeerPairingURI.parse(uri("host=192.168.1.182&port=8765&secret=s3cret")) == nil)
        #expect(PeerPairingURI.parse(uri("hosts=192.168.1.182&port=8765&invitation=i&secret=s&spki=\(spki)")) == nil)
    }

    @Test func otherVersionsAreRejected() {
        #expect(PeerPairingURI.parse(uri("v=3&hosts=10.0.0.2&port=8765&invitation=i&secret=s&spki=\(spki)")) == nil)
    }

    @Test func thePinIsRequiredAndMustBeAWellFormedFingerprint() {
        #expect(PeerPairingURI.parse(uri("v=2&hosts=10.0.0.2&port=8765&invitation=i&secret=s")) == nil)
        #expect(PeerPairingURI.parse(uri("v=2&hosts=10.0.0.2&port=8765&invitation=i&secret=s&spki=not-a-pin")) == nil)
    }

    @Test func hostsMustNotBeEmpty() {
        #expect(PeerPairingURI.parse(uri("v=2&hosts=&port=8765&invitation=i&secret=s&spki=\(spki)")) == nil)
        #expect(PeerPairingURI.parse(uri("v=2&port=8765&invitation=i&secret=s&spki=\(spki)")) == nil)
        #expect(PeerPairingURI.parse(uri("v=2&hosts=%2C%20&port=8765&invitation=i&secret=s&spki=\(spki)")) == nil)
    }

    @Test func thePortMustBeAPortNumber() {
        for port in ["0", "65536", "abc", "-1", ""] {
            #expect(PeerPairingURI.parse(uri("v=2&hosts=10.0.0.2&port=\(port)&invitation=i&secret=s&spki=\(spki)")) == nil)
        }
        #expect(PeerPairingURI.parse(uri("v=2&hosts=10.0.0.2&invitation=i&secret=s&spki=\(spki)")) == nil)
        #expect(PeerPairingURI.parse(uri("v=2&hosts=10.0.0.2&port=1&invitation=i&secret=s&spki=\(spki)"))?.port == 1)
        #expect(PeerPairingURI.parse(uri("v=2&hosts=10.0.0.2&port=65535&invitation=i&secret=s&spki=\(spki)"))?.port == 65535)
    }

    @Test func theInvitationAndSecretAreRequired() {
        #expect(PeerPairingURI.parse(uri("v=2&hosts=10.0.0.2&port=8765&secret=s&spki=\(spki)")) == nil)
        #expect(PeerPairingURI.parse(uri("v=2&hosts=10.0.0.2&port=8765&invitation=i&spki=\(spki)")) == nil)
    }

    @Test func otherSchemesAndActionsAreRejected() {
        #expect(PeerPairingURI.parse("https://pair?v=2&hosts=10.0.0.2&port=8765&invitation=i&secret=s&spki=\(spki)") == nil)
        #expect(PeerPairingURI.parse("uxmusic://other?v=2&hosts=10.0.0.2&port=8765&invitation=i&secret=s&spki=\(spki)") == nil)
        #expect(PeerPairingURI.parse("not a uri") == nil)
    }
}
