import Foundation

/// The plain values of the settings page: Go's settings (through the contract) and the Mac's display preferences.
/// Writes go to the contract as single-field changes (`SettingsStore.apply`) or to `DisplayPreferences`.
struct AppSettings: Equatable, Sendable {
    var analysedQueueEnabled = false
    var cdRipMode = "secure"
    var hiddenDeviceIds: [String] = []
    var visualiserMode = "active"
    var enableEasterEggs = true
    var gridDensity = GridDensity.standard

    /// Before the first read, `contract` is nil and the contract fields keep the web UI's defaults.
    init(contract: ContractSettings? = nil, display: DisplayPreferences) {
        if let contract {
            analysedQueueEnabled = contract.analysedQueueEnabled
            cdRipMode = contract.cdRipMode
            hiddenDeviceIds = contract.hiddenOutputIds
        }
        visualiserMode = display.visualiserMode
        enableEasterEggs = display.enableEasterEggs
        gridDensity = display.gridDensity
    }
}
