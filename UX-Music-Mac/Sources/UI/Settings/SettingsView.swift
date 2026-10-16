import SwiftUI

/// The in-window settings page (`#settings-modal-overlay` / `#settings-page`): a dimmed overlay with a
/// `--bg-light` panel (96% x 90% of the window, at most 1200 wide) holding the header, the category list
/// with its search box, and the selected category. Every control saves at once, like the web page.
struct SettingsOverlay: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        GeometryReader { proxy in
            ZStack {
                Color.black.opacity(0.55)
                    .contentShape(Rectangle())
                    .onTapGesture {}
                SettingsPanel()
                    .frame(width: min(1200, proxy.size.width * 0.96), height: proxy.size.height * 0.90)
            }
        }
        .transition(.opacity)
    }
}

private struct SettingsPanel: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        VStack(spacing: 0) {
            header
            Theme.bgDark.frame(height: 1)
            HStack(spacing: 0) {
                SettingsNav().frame(width: 220)
                Theme.bgDark.frame(width: 1)
                SettingsContent()
            }
        }
        .background(Theme.bgLight)
        .clipShape(RoundedRectangle(cornerRadius: 8))
        .shadow(color: .black.opacity(0.5), radius: 15, y: 5)
        .foregroundStyle(Theme.textPrimary)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("設定")
    }

    private var header: some View {
        HStack {
            Text("設定").font(.system(size: 24, weight: .bold)).accessibilityAddTraits(.isHeader)
            Spacer()
            Button { model.closeSettings() } label: {
                Text("閉じる")
                    .font(.system(size: 14))
                    .foregroundStyle(Theme.textSecondary)
                    .padding(.horizontal, 16).padding(.vertical, 8)
                    .background(Capsule().fill(Theme.bgDarkest))
                    .overlay(Capsule().strokeBorder(Theme.bgLight, lineWidth: 1))
            }
            .buttonStyle(.plain)
            .accessibilityLabel("設定を閉じる")
        }
        .padding(.horizontal, 24).padding(.vertical, 18)
    }
}

/// `.settings-nav`: the search box and the category buttons.
private struct SettingsNav: View {
    @Environment(AppModel.self) private var model
    @FocusState private var searchFocused: Bool

    var body: some View {
        @Bindable var model = model
        let matching = SettingsSearch.sectionsWithMatch(for: model.settingsQuery, showsAdvancedYouTube: model.settings.values.enableYoutubeAdvancedModes)
        VStack(alignment: .leading, spacing: 12) {
            TextField("", text: $model.settingsQuery, prompt: Text("設定を検索...").foregroundStyle(Theme.textMuted))
                .textFieldStyle(.plain)
                .font(.system(size: 13))
                .focused($searchFocused)
                .padding(.horizontal, 10).padding(.vertical, 8)
                .background(RoundedRectangle(cornerRadius: 6).fill(Theme.bgDark))
                .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(Theme.bgDark, lineWidth: 1))
                .accessibilityLabel("設定を検索")
            VStack(spacing: 2) {
                ForEach(SettingsSection.allCases) { section in
                    NavItem(section: section, isActive: model.settingsSection == section, hasMatch: matching.contains(section))
                }
            }
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 12).padding(.vertical, 16)
    }
}

private struct NavItem: View {
    let section: SettingsSection
    let isActive: Bool
    let hasMatch: Bool
    @Environment(AppModel.self) private var model
    @State private var isHovered = false

    var body: some View {
        Button { model.settingsSection = section } label: {
            Text(section.title)
                .font(.system(size: 13, weight: isActive ? .bold : .regular))
                .foregroundStyle(isActive || isHovered ? Theme.textPrimary : Theme.textSecondary)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, 12).padding(.vertical, 10)
                .background {
                    RoundedRectangle(cornerRadius: 6).fill(
                        isActive ? AnyShapeStyle(LinearGradient(colors: [Color(red: 236 / 255, green: 72 / 255, blue: 153 / 255, opacity: 0.18),
                                                                          Color(red: 59 / 255, green: 130 / 255, blue: 246 / 255, opacity: 0.18)],
                                                                 startPoint: .leading, endPoint: .trailing))
                                 : AnyShapeStyle(isHovered ? Theme.bgHover : Color.clear))
                }
                .contentShape(RoundedRectangle(cornerRadius: 6))
        }
        .buttonStyle(.plain)
        .opacity(hasMatch ? 1 : 0.35)
        .onHover { isHovered = $0 }
        .accessibilityAddTraits(isActive ? .isSelected : [])
    }
}

/// `.settings-content`: the selected category, its groups filtered by the search text.
private struct SettingsContent: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        let advanced = model.settings.values.enableYoutubeAdvancedModes
        let items = SettingsCatalogue.items(in: model.settingsSection, showsAdvancedYouTube: advanced)
            .filter { SettingsSearch.matches(model.settingsQuery, item: $0) }
        ScrollView {
            VStack(spacing: 20) {
                ForEach(items) { item in
                    SettingsGroup { SettingsItemView(item: item) }
                }
            }
            .frame(maxWidth: 760, alignment: .leading)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 24).padding(.top, 20).padding(.bottom, 32)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// `.setting-group`: a `--bg-dark` card with 15px inside.
struct SettingsGroup<Content: View>: View {
    @ViewBuilder let content: Content

    var body: some View {
        content
            .padding(15)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(RoundedRectangle(cornerRadius: 8).fill(Theme.bgDark))
    }
}

/// Renders one catalogue item with its control.
private struct SettingsItemView: View {
    let item: SettingsItem
    @Environment(AppModel.self) private var model

    var body: some View {
        let settings = model.settings.values
        VStack(alignment: .leading, spacing: 0) {
            Text(item.title).font(.system(size: 16, weight: .bold)).padding(.bottom, 4).accessibilityAddTraits(.isHeader)
            if let description = item.description {
                Text(description).font(.system(size: 12)).foregroundStyle(Theme.textSecondary).padding(.bottom, 15)
            }
            control(settings)
        }
    }

    @ViewBuilder
    private func control(_ settings: AppSettings) -> some View {
        switch item.id {
        case "other": OtherSettings(item: item)
        case "gridDensity": GridDensityPicker().padding(.top, 0)
        case "audioDevices": AudioDeviceManagement()
        case "equaliser": EqualiserView(layout: .settings, windowHeight: 800).padding(.top, 15)
        case "importMode": RadioGroup(options: item.options, selection: settings.importMode) { model.settings.save("importMode", .string($0)) }
        case "cdRipMode": RadioGroup(options: item.options, selection: settings.cdRipMode) { model.settings.save("cdRipMode", .string($0)) }
        case "visualiserMode": RadioGroup(options: item.options, selection: settings.visualizerMode) { model.settings.save("visualizerMode", .string($0)) }
        case "youtubeMode":
            RadioGroup(options: SettingsCatalogue.visibleOptions(of: item, showsAdvancedYouTube: settings.enableYoutubeAdvancedModes),
                       selection: settings.youtubePlaybackMode) { model.settings.save("youtubePlaybackMode", .string($0)) }
        case "youtubeQuality":
            RadioGroup(options: item.options, selection: settings.youtubeDownloadQuality) { model.settings.save("youtubeDownloadQuality", .string($0)) }
                .disabled(settings.youtubePlaybackMode != "download")
                .opacity(settings.youtubePlaybackMode != "download" ? 0.5 : 1)
        case "licences": LicenceListView()
        default: EmptyView()
        }
    }
}

/// `.radio-group`: rows with a ring that fills with a pink → blue dot when chosen.
struct RadioGroup: View {
    let options: [SettingsOption]
    let selection: String
    let onSelect: (String) -> Void

    var body: some View {
        VStack(spacing: 0) {
            ForEach(Array(options.enumerated()), id: \.element.id) { index, option in
                RadioRow(option: option, isSelected: selection == option.value, showsDivider: index > 0) { onSelect(option.value) }
            }
        }
        .accessibilityElement(children: .contain)
    }
}

private struct RadioRow: View {
    let option: SettingsOption
    let isSelected: Bool
    let showsDivider: Bool
    let action: () -> Void
    @State private var isHovered = false

    var body: some View {
        Button(action: action) {
            HStack(spacing: 15) {
                ZStack {
                    Circle().strokeBorder(isSelected ? Theme.highlightPink : Theme.textSecondary, lineWidth: 2)
                    if isSelected {
                        Circle().fill(LinearGradient(colors: [Theme.highlightPink, Theme.highlightBlue], startPoint: .bottomLeading, endPoint: .topTrailing))
                            .frame(width: 10.4, height: 10.4)
                    }
                }
                .frame(width: 18.4, height: 18.4)
                VStack(alignment: .leading, spacing: 4) {
                    Text(option.title).font(.system(size: 13, weight: .semibold)).foregroundStyle(Theme.textPrimary)
                    Text(option.detail).font(.system(size: 12)).foregroundStyle(Color(hex: 0xB3B3B3)).fixedSize(horizontal: false, vertical: true)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .padding(.horizontal, 4).padding(.vertical, 10)
            .background(RoundedRectangle(cornerRadius: 4).fill(isHovered ? Color(hex: 0x3A3A3A) : .clear))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { isHovered = $0 }
        .overlay(alignment: .top) { if showsDivider { Color.white.opacity(0.06).frame(height: 1) } }
        .accessibilityAddTraits(isSelected ? .isSelected : [])
    }
}

/// A `.checkbox-group` row: title and detail on the left, the pill switch on the right.
struct ToggleRow: View {
    let title: String
    let detail: String
    let isOn: Bool
    let showsDivider: Bool
    let onChange: (Bool) -> Void

    var body: some View {
        Button { onChange(!isOn) } label: {
            HStack(spacing: 16) {
                VStack(alignment: .leading, spacing: 4) {
                    Text(title).font(.system(size: 13, weight: .semibold)).foregroundStyle(Theme.textPrimary)
                    Text(detail).font(.system(size: 12)).foregroundStyle(Theme.textSecondary).lineSpacing(3).fixedSize(horizontal: false, vertical: true)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                PillSwitch(isOn: isOn)
            }
            .padding(.vertical, 10)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .overlay(alignment: .top) { if showsDivider { Color.white.opacity(0.06).frame(height: 1) } }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(title)
        .accessibilityValue(isOn ? "オン" : "オフ")
        .accessibilityAddTraits(.isToggle)
    }
}

/// The 38x22 toggle of the settings page: dark track with a grey knob, the gradient with a white knob when on.
private struct PillSwitch: View {
    let isOn: Bool

    var body: some View {
        ZStack(alignment: .leading) {
            Capsule().fill(isOn ? AnyShapeStyle(LinearGradient(colors: [Theme.highlightPink, Theme.highlightBlue], startPoint: .bottomLeading, endPoint: .topTrailing)) : AnyShapeStyle(Theme.bgDarkest))
            Capsule().strokeBorder(isOn ? Color.clear : Theme.bgLight, lineWidth: 1)
            Circle().fill(isOn ? Color.white : Theme.textSecondary).frame(width: 18, height: 18).offset(x: isOn ? 17 : 1)
        }
        .frame(width: 38, height: 22)
        .animation(.easeOut(duration: 0.15), value: isOn)
    }
}

/// 一般 > その他: Analysed Queue (with its period slider) and the easter egg switch.
private struct OtherSettings: View {
    let item: SettingsItem
    @Environment(AppModel.self) private var model
    @State private var sliderValue: Double = 2

    var body: some View {
        let settings = model.settings.values
        VStack(spacing: 0) {
            ToggleRow(title: item.options[0].title, detail: item.options[0].detail, isOn: settings.analysedQueueEnabled, showsDivider: false) { enabled in
                model.settings.save(AppSettings.analysedQueuePatch(enabled: enabled, sliderIndex: Int(sliderValue)))
            }
            if settings.analysedQueueEnabled {
                VStack(alignment: .leading, spacing: 5) {
                    Text("スコアの有効期間: \(AppSettings.decayLabels[Int(sliderValue)])").font(.system(size: 12)).foregroundStyle(Theme.textSecondary)
                    Slider(value: $sliderValue, in: 0...4, step: 1) { editing in
                        if !editing { model.settings.save(AppSettings.analysedQueuePatch(enabled: true, sliderIndex: Int(sliderValue))) }
                    }
                    .accessibilityLabel("スコアの有効期間")
                    .accessibilityValue(AppSettings.decayLabels[Int(sliderValue)])
                }
                .padding(.leading, 16).padding(.vertical, 8)
                .overlay(alignment: .leading) { Theme.bgLight.frame(width: 2) }
                .padding(.vertical, 4)
            }
            ToggleRow(title: item.options[1].title, detail: item.options[1].detail, isOn: settings.enableEasterEggs, showsDivider: true) { value in
                model.settings.save("enableEasterEggs", .bool(value))
            }
        }
        .onAppear { sliderValue = Double(settings.decaySliderIndex) }
    }
}

/// 再生・オーディオ > オーディオデバイス: 「表示するデバイスを管理...」 opens the checkbox list.
private struct AudioDeviceManagement: View {
    @Environment(AppModel.self) private var model
    @State private var isOpen = false

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Button {
                isOpen.toggle()
                if isOpen { Task { await model.devices.refresh() } }
            } label: {
                Text("表示するデバイスを管理...")
                    .font(.system(size: 14))
                    .foregroundStyle(Theme.textSecondary)
                    .padding(.horizontal, 16).padding(.vertical, 8)
                    .background(Capsule().fill(Theme.bgDarkest))
                    .overlay(Capsule().strokeBorder(Theme.bgLight, lineWidth: 1))
            }
            .buttonStyle(.plain)
            .padding(.top, 10)
            .accessibilityAddTraits(.isButton)
            .accessibilityValue(isOpen ? "展開済み" : "折りたたみ")

            if isOpen {
                let rows = OutputDeviceList.managementRows(devices: model.devices.devices, hiddenIDs: model.settings.values.hiddenDeviceIds)
                ScrollView {
                    VStack(spacing: 0) {
                        ForEach(rows) { row in DeviceCheckRow(row: row) }
                    }
                }
                .frame(maxHeight: 240)
                .padding(.vertical, 10)
                .overlay(alignment: .top) { Theme.bgDark.frame(height: 1) }
                .overlay(alignment: .bottom) { Theme.bgDark.frame(height: 1) }
                .padding(.top, 10)
            }
        }
    }
}

private struct DeviceCheckRow: View {
    let row: OutputDeviceList.ManagementRow
    @Environment(AppModel.self) private var model
    @State private var isHovered = false

    var body: some View {
        Button {
            let hidden = OutputDeviceList.hiddenIDs(settingVisible: !row.isVisible, id: row.id, devices: model.devices.devices,
                                                    currentHidden: model.settings.values.hiddenDeviceIds)
            model.settings.save("hiddenDeviceIds", .array(hidden.map { .string($0) }))
        } label: {
            HStack(spacing: 15) {
                Image(systemName: row.isVisible ? "checkmark.square.fill" : "square")
                    .font(.system(size: 18))
                    .foregroundStyle(row.isVisible ? Theme.accent : Theme.textSecondary)
                Text(row.title).font(.system(size: 14)).foregroundStyle(Theme.textPrimary)
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 15).padding(.vertical, 12)
            .background(RoundedRectangle(cornerRadius: 4).fill(isHovered ? Theme.bgHover : .clear))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { isHovered = $0 }
        .accessibilityLabel(row.title)
        .accessibilityValue(row.isVisible ? "表示" : "非表示")
        .accessibilityAddTraits(.isToggle)
    }
}

/// 詳細 > ライセンス情報: the collapsible, scrolling list (`.licence-details`).
private struct LicenceListView: View {
    @State private var isOpen = false

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Button { isOpen.toggle() } label: {
                HStack(spacing: 6) {
                    Text("▶").font(.system(size: 9)).rotationEffect(.degrees(isOpen ? 90 : 0))
                    Text("ライセンス情報").font(.system(size: 13, weight: .semibold))
                }
                .foregroundStyle(Theme.textSecondary)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .animation(.easeOut(duration: 0.2), value: isOpen)
            .accessibilityValue(isOpen ? "展開済み" : "折りたたみ")
            if isOpen {
                ScrollView {
                    VStack(alignment: .leading, spacing: 16) {
                        ForEach(LicenceList.sections, id: \.title) { section in
                            VStack(alignment: .leading, spacing: 8) {
                                Text(section.title.uppercased())
                                    .font(.system(size: 11, weight: .semibold)).tracking(0.66)
                                    .foregroundStyle(Theme.textSecondary.opacity(0.7))
                                ForEach(Array(section.entries.enumerated()), id: \.offset) { index, entry in
                                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                                        Text(entry.name).font(.system(size: 11, design: .monospaced)).frame(maxWidth: .infinity, alignment: .leading)
                                        HStack(spacing: 6) {
                                            Text(entry.licence)
                                                .font(.system(size: 10, weight: .semibold))
                                                .foregroundStyle(entry.isProprietary ? Color(hex: 0xF6AD55) : Color(hex: 0x63B3ED))
                                                .padding(.horizontal, 6).padding(.vertical, 1)
                                                .background(RoundedRectangle(cornerRadius: 3).fill((entry.isProprietary ? Color(hex: 0xF6AD55) : Color(hex: 0x63B3ED)).opacity(0.15)))
                                                .overlay(RoundedRectangle(cornerRadius: 3).strokeBorder((entry.isProprietary ? Color(hex: 0xF6AD55) : Color(hex: 0x63B3ED)).opacity(0.3), lineWidth: 1))
                                            if !entry.note.isEmpty { Text(entry.note).font(.system(size: 11)).foregroundStyle(Theme.textSecondary) }
                                        }
                                    }
                                    .padding(.vertical, 5)
                                    .overlay(alignment: .top) { if index > 0 { Theme.bgLight.frame(height: 1) } }
                                }
                            }
                        }
                    }
                    .padding(.trailing, 4)
                }
                .frame(maxHeight: 260)
            }
        }
    }
}
