import OpenAPIURLSession
import OpenAPIRuntime
import Foundation
import UXMAPITypes

/// Builds a generated client over the stock URLSession transport (compile check on every platform).
public func makeClient(serverURL: URL) -> Client {
    Client(serverURL: serverURL, transport: URLSessionTransport())
}
