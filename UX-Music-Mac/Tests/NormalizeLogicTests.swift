import Foundation
import Testing
@testable import UX_Music

private func json(_ literal: String) throws -> JSONValue { try JSONDecoder().decode(JSONValue.self, from: Data(literal.utf8)) }

private func row(_ path: String, id: String? = nil, loudness: Double? = nil, truePeak: Double? = nil,
                 status: NormalizeRowStatus = .pending, selected: Bool = true) -> NormalizeRow {
    var row = NormalizeRow(id: id ?? path, path: path)
    row.loudness = loudness
    row.truePeak = truePeak
    row.status = status
    row.isSelected = selected
    return row
}

struct NormalizeStoredLoudnessTests {
    @Test func bothStoredShapesAreRead() throws {
        let stored = NormalizeStoredLoudness.parse(try json("""
        {"/m/legacy.mp3": -14.5, "/m/current.flac": {"loudness": -20.25, "truePeak": -1.5}, "/m/broken.wav": {"truePeak": -1}, "/m/text.wav": "loud"}
        """))
        #expect(stored.entry(for: "/m/legacy.mp3") == NormalizeStoredLoudness.Entry(loudness: -14.5, truePeak: nil))
        #expect(stored.entry(for: "/m/current.flac") == NormalizeStoredLoudness.Entry(loudness: -20.25, truePeak: -1.5))
        #expect(stored.entry(for: "/m/broken.wav") == nil)
        #expect(stored.entry(for: "/m/text.wav") == nil)
        #expect(stored.entry(for: "/m/none.wav") == nil)
    }

    @Test func aNonObjectPayloadIsEmpty() throws {
        #expect(NormalizeStoredLoudness.parse(.null).entry(for: "/a") == nil)
        let array = try json("[1,2]")
        #expect(NormalizeStoredLoudness.parse(array).entry(for: "/a") == nil)
    }

    @Test func lookupFindsTheOtherUnicodeNormalisationForm() throws {
        let nfd = "/m/が.flac".decomposedStringWithCanonicalMapping
        let nfc = "/m/が.flac".precomposedStringWithCanonicalMapping
        let stored = NormalizeStoredLoudness.parse(.object([nfd: .number(-18)]))
        #expect(stored.entry(for: nfc)?.loudness == -18)
        #expect(stored.entry(for: nfd)?.loudness == -18)
    }
}

struct NormalizeLibraryPathsTests {
    @Test func youTubeLinksAreNotFiles() throws {
        let paths = NormalizeLibraryPaths.paths(from: try json(#"[{"path":"https://www.youtube.com/watch?v=x"},{"path":"/m/a.flac"},{"path":"relative/a.flac"}]"#))
        #expect(paths == ["/m/a.flac"])
    }

    @Test func pathsComeFromLocalSongsOnly() throws {
        let paths = NormalizeLibraryPaths.paths(from: try json("""
        [{"path":"/m/a.flac","title":"A"},{"title":"remote"},{"path":""},{"path":"/m/b.mp3"},"junk",{"path":3}]
        """))
        #expect(paths == ["/m/a.flac", "/m/b.mp3"])
        #expect(NormalizeLibraryPaths.paths(from: .null).isEmpty)
    }
}

struct NormalizeFileFilterTests {
    @Test func supportedExtensionsAreAudioAndCaseInsensitive() {
        for path in ["/a.mp3", "/a.FLAC", "/a.wav", "/a.m4a", "/a.Ogg"] { #expect(NormalizeFileFilter.isSupported(path)) }
        for path in ["/a.txt", "/a", "/a.lrc", "/a.mp3.bak"] { #expect(!NormalizeFileFilter.isSupported(path)) }
    }

    @Test func hiddenAndAppleDoubleFilesAreSkipped() {
        #expect(!NormalizeFileFilter.isSupported("/m/._a.mp3"))
        #expect(!NormalizeFileFilter.isSupported("/m/.hidden.flac"))
        #expect(!NormalizeFileFilter.isSupported("/m/.DS_Store"))
    }

    @Test func foldersAreWalkedRecursivelyAndSorted() throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent("norm-filter-\(UUID().uuidString)")
        let fm = FileManager.default
        defer { try? fm.removeItem(at: root) }
        try fm.createDirectory(at: root.appendingPathComponent("b/deep"), withIntermediateDirectories: true)
        try fm.createDirectory(at: root.appendingPathComponent(".hiddenDir"), withIntermediateDirectories: true)
        for name in ["b/z.flac", "a.mp3", "b/deep/c.WAV", "notes.txt", "._a.mp3", ".hiddenDir/x.mp3"] {
            fm.createFile(atPath: root.appendingPathComponent(name).path, contents: Data())
        }
        let single = root.appendingPathComponent("a.mp3")
        let found = NormalizeFileFilter.collect(from: [root, single, root.appendingPathComponent("notes.txt")])
        let relative = found.map { String($0.dropFirst(root.path.count)) }
        #expect(relative == ["/a.mp3", "/b/deep/c.WAV", "/b/z.flac"])
    }
}

struct NormalizeRowListTests {
    @Test func addingFilesFillsStoredLoudnessAsAnalysed() throws {
        var list = NormalizeRowList()
        let stored = NormalizeStoredLoudness.parse(try json(#"{"/m/a.flac":{"loudness":-20,"truePeak":-2},"/m/b.mp3":-15}"#))
        var counter = 0
        let added = list.add(paths: ["/m/a.flac", "/m/b.mp3", "/m/c.wav"], stored: stored, newID: { counter += 1; return "id\(counter)" })
        #expect(added == 3)
        #expect(list.rows.map(\.id) == ["id1", "id2", "id3"])
        #expect(list.rows[0].status == .analysed)
        #expect(list.rows[0].loudness == -20)
        #expect(list.rows[0].truePeak == -2)
        #expect(list.rows[1].status == .analysed)
        #expect(list.rows[1].truePeak == nil)
        #expect(list.rows[2].status == .pending)
        #expect(list.rows[2].loudness == nil)
        #expect(list.rows.allSatisfy { $0.isSelected })
        #expect(list.rows[0].name == "a.flac")
    }

    @Test func aPathAlreadyInTheListIsNotAddedTwice() {
        var list = NormalizeRowList()
        #expect(list.add(paths: ["/m/a.flac", "/m/a.flac"]) == 1)
        #expect(list.add(paths: ["/m/a.flac", "/m/b.flac"]) == 1)
        #expect(list.rows.count == 2)
    }

    @Test func junkFilesAreNotAdded() {
        var list = NormalizeRowList()
        #expect(list.add(paths: ["/m/._a.mp3", "/m/.DS_Store", "", "/m/ok.mp3"]) == 1)
        #expect(list.rows.map(\.path) == ["/m/ok.mp3"])
    }

    @Test func resultsAreFoundByIDThenByPath() {
        var list = NormalizeRowList()
        _ = list.add(paths: ["/m/a.flac", "/m/b.flac"])
        let first = list.rows[0]
        #expect(list.index(id: first.id, path: nil) == 0)
        #expect(list.index(id: "7", path: "/m/b.flac") == 1) // the id was coerced on the way: the path still finds it
        #expect(list.index(id: nil, path: "/m/b.flac") == 1)
        #expect(list.index(id: "", path: "") == nil)
        #expect(list.index(id: "nope", path: "/nope") == nil)
    }

    @Test func selectionStateFollowsTheRows() {
        var list = NormalizeRowList()
        #expect(list.selectionState == .none)
        _ = list.add(paths: ["/a.mp3", "/b.mp3"])
        #expect(list.selectionState == .all)
        list.setSelected(list.rows[0].id, false)
        #expect(list.selectionState == .some)
        list.setAllSelected(false)
        #expect(list.selectionState == .none)
        list.setAllSelected(true)
        #expect(list.selectionState == .all)
    }

    @Test func analyseTargetsArePendingOrFailedSelectedRowsAndReanalyseTargetsTheRest() {
        var list = NormalizeRowList()
        _ = list.add(paths: ["/p.mp3", "/e.mp3", "/a.mp3", "/d.mp3", "/off.mp3", "/busy.mp3"])
        list.rows[1].status = .error
        list.rows[2].status = .analysed
        list.rows[3].status = .done
        list.rows[4].isSelected = false
        list.rows[5].busy = .analysing
        #expect(list.analyseCandidates.map(\.path) == ["/p.mp3", "/e.mp3"])
        #expect(list.reanalyseCandidates.map(\.path) == ["/a.mp3", "/d.mp3"])
    }

    @Test func applyTargetsNeedAValueAndASelection() {
        var list = NormalizeRowList()
        _ = list.add(paths: ["/a.mp3", "/pending.mp3", "/done.mp3", "/off.mp3", "/err.mp3"])
        list.rows[0].status = .analysed; list.rows[0].loudness = -20
        list.rows[2].status = .done; list.rows[2].loudness = -21
        list.rows[3].status = .analysed; list.rows[3].loudness = -22; list.rows[3].isSelected = false
        list.rows[4].status = .error
        #expect(list.applyCandidates.map(\.path) == ["/a.mp3", "/done.mp3"])
    }

    @Test func aBusyRowIsNeverATarget() {
        var list = NormalizeRowList()
        _ = list.add(paths: ["/a.mp3"])
        list.rows[0].status = .analysed; list.rows[0].loudness = -20
        list.markBusy(ids: [list.rows[0].id], .applying)
        #expect(list.applyCandidates.isEmpty)
        #expect(list.reanalyseCandidates.isEmpty)
        list.clearBusy()
        #expect(list.applyCandidates.count == 1)
    }

    @Test func aSuccessfulAnalysisStoresTheValues() {
        var list = NormalizeRowList()
        _ = list.add(paths: ["/a.flac"])
        list.markBusy(ids: [list.rows[0].id], .analysing)
        list.rows[0].message = "old"
        list.record(analysis: NormalizeOutcome(success: true, loudness: -23.4, truePeak: -0.8, outputPath: nil, error: nil), at: 0)
        #expect(list.rows[0].status == .analysed)
        #expect(list.rows[0].loudness == -23.4)
        #expect(list.rows[0].truePeak == -0.8)
        #expect(list.rows[0].busy == nil)
        #expect(list.rows[0].message == nil)
    }

    @Test func aFailedAnalysisKeepsTheMessageOnTheRow() {
        var list = NormalizeRowList()
        _ = list.add(paths: ["/a.flac"])
        list.record(analysis: NormalizeOutcome(success: false, loudness: nil, truePeak: nil, outputPath: nil, error: "ffmpeg failed: exit status 1"), at: 0)
        #expect(list.rows[0].status == .error)
        #expect(list.rows[0].message == "ffmpeg failed: exit status 1")
    }

    @Test func aFailureWithoutTextStillSaysSomething() {
        var list = NormalizeRowList()
        _ = list.add(paths: ["/a.flac"])
        list.record(analysis: NormalizeOutcome(success: false, loudness: nil, truePeak: nil, outputPath: nil, error: nil), at: 0)
        #expect(list.rows[0].message == NormalizeWording.unknownError)
    }

    @Test func aFailedAnalysisOfAnAnalysedRowKeepsItsOldValue() {
        var list = NormalizeRowList()
        _ = list.add(paths: ["/a.flac"], stored: .parse(.object(["/a.flac": .number(-20)])))
        list.record(analysis: NormalizeOutcome(success: false, loudness: nil, truePeak: nil, outputPath: nil, error: "boom"), at: 0)
        #expect(list.rows[0].status == .error)
        #expect(list.rows[0].loudness == -20)
    }

    @Test func applyingInPlaceMarksTheRowAnalysedAtTheStoredNewValue() {
        var list = NormalizeRowList()
        _ = list.add(paths: ["/a.flac"], stored: .parse(try! json(#"{"/a.flac":{"loudness":-23,"truePeak":-4}}"#)))
        let outcome = NormalizeOutcome(success: true, loudness: nil, truePeak: nil, outputPath: "/a.flac", error: nil)
        list.record(normalisation: outcome, at: 0, mode: .overwrite, gain: 5, refreshedLoudness: -18)
        #expect(list.rows[0].status == .analysed)
        #expect(list.rows[0].loudness == -18)
        #expect(list.rows[0].truePeak == 1) // -4 dB + 5 dB
        #expect(list.rows[0].message == NormalizeWording.appliedNote(gain: 5))
    }

    @Test func withoutARefreshedValueTheNewLoudnessIsOldPlusGain() {
        var list = NormalizeRowList()
        _ = list.add(paths: ["/a.flac"], stored: .parse(.object(["/a.flac": .number(-23)])))
        list.record(normalisation: NormalizeOutcome(success: true, loudness: nil, truePeak: nil, outputPath: nil, error: nil),
                    at: 0, mode: .overwrite, gain: 4.5, refreshedLoudness: nil)
        #expect(list.rows[0].loudness == -18.5)
    }

    @Test func writingToAnotherFolderLeavesTheOriginalValueAndMarksItDone() {
        var list = NormalizeRowList()
        _ = list.add(paths: ["/a.flac"], stored: .parse(.object(["/a.flac": .number(-23)])))
        let outcome = NormalizeOutcome(success: true, loudness: nil, truePeak: nil, outputPath: "/out/a.flac", error: nil)
        list.record(normalisation: outcome, at: 0, mode: .folder, gain: 5, refreshedLoudness: nil)
        #expect(list.rows[0].status == .done)
        #expect(list.rows[0].loudness == -23)
        #expect(list.rows[0].message == NormalizeWording.savedNote(path: "/out/a.flac"))
    }

    @Test func aFailedApplyKeepsTheValueAndShowsTheError() {
        var list = NormalizeRowList()
        _ = list.add(paths: ["/a.flac"], stored: .parse(.object(["/a.flac": .number(-23)])))
        list.record(normalisation: NormalizeOutcome(success: false, loudness: nil, truePeak: nil, outputPath: nil, error: "disk full"),
                    at: 0, mode: .overwrite, gain: 5, refreshedLoudness: nil)
        #expect(list.rows[0].status == .error)
        #expect(list.rows[0].loudness == -23)
        #expect(list.rows[0].message == "disk full")
    }
}

struct NormalizeCancellationTests {
    @Test func aCancelledFileGoesBackToItsStateWithoutAnError() {
        var list = NormalizeRowList()
        _ = list.add(paths: ["/a.flac", "/b.flac"], stored: .parse(.object(["/b.flac": .number(-20)])))
        let cancelled = NormalizeOutcome(success: false, loudness: nil, truePeak: nil, outputPath: nil, error: NormalizeWording.cancelledError)
        list.markBusy(ids: list.rows.map(\.id), .applying)
        list.record(analysis: cancelled, at: 0)
        list.record(normalisation: cancelled, at: 1, mode: .overwrite, gain: 2, refreshedLoudness: nil)
        #expect(list.rows[0].status == .pending && list.rows[0].message == nil && list.rows[0].busy == nil)
        #expect(list.rows[1].status == .analysed && list.rows[1].loudness == -20 && list.rows[1].message == nil)
    }
}

struct NormalizeGainTests {
    @Test func gainIsTargetMinusCurrent() {
        #expect(NormalizeGain.gain(target: -18, current: -23.5) == 5.5)
        #expect(NormalizeGain.gain(target: -18, current: -12) == -6)
    }

    @Test func targetDefaultsAndRange() {
        #expect(NormalizeGain.defaultTarget == -18)
        #expect(NormalizeGain.targetRange == -24 ... -6)
        #expect(NormalizeGain.clamped(-3) == -6)
        #expect(NormalizeGain.clamped(-40) == -24)
        #expect(NormalizeGain.clamped(-18) == -18)
    }

    @Test func onlyWavAndFlacCanClip() {
        #expect(NormalizeGain.clips(path: "/a.WAV", gain: 3, truePeak: -2))
        #expect(NormalizeGain.clips(path: "/a.flac", gain: 3, truePeak: -2))
        #expect(!NormalizeGain.clips(path: "/a.mp3", gain: 3, truePeak: -2))
        #expect(!NormalizeGain.clips(path: "/a.m4a", gain: 3, truePeak: -2))
    }

    @Test func clippingNeedsThePeakToCrossZero() {
        #expect(!NormalizeGain.clips(path: "/a.flac", gain: 2, truePeak: -2)) // lands exactly on 0 dB
        #expect(NormalizeGain.clips(path: "/a.flac", gain: 2.01, truePeak: -2))
        #expect(!NormalizeGain.clips(path: "/a.flac", gain: -3, truePeak: 1))
        #expect(!NormalizeGain.clips(path: "/a.flac", gain: 9, truePeak: nil))
    }

    @Test func theSafeGainBringsThePeakBackToZero() {
        #expect(NormalizeGain.clippingSafeGain(3, truePeak: -2) == 2)
        #expect(NormalizeGain.clippingSafeGain(1, truePeak: -2) == 1)
        #expect(NormalizeGain.clippingSafeGain(3, truePeak: nil) == 3)
    }

    @Test func formatting() {
        #expect(NormalizeGain.lufsText(-18.456) == "-18.46 LUFS")
        #expect(NormalizeGain.gainText(5.5) == "+5.50 dB")
        #expect(NormalizeGain.gainText(-2) == "-2.00 dB")
        #expect(NormalizeGain.gainText(0) == "0.00 dB")
        #expect(NormalizeGain.targetText(-18) == "-18.0 LUFS")
    }
}

struct NormalizeApplyAssessmentTests {
    private func assessment(_ rows: [NormalizeRow], target: Double = -18, mode: NormalizeOutputMode = .overwrite) -> NormalizeApplyAssessment {
        NormalizeApplyAssessment(rows: rows, target: target, mode: mode)
    }

    @Test func gainsAreTargetMinusLoudness() {
        let plan = assessment([row("/a.mp3", loudness: -23, status: .analysed), row("/b.m4a", loudness: -12, status: .analysed)])
        #expect(plan.jobFiles(preventClipping: false) == [NormalizeJobFile(id: "/a.mp3", path: "/a.mp3", gain: 5), NormalizeJobFile(id: "/b.m4a", path: "/b.m4a", gain: -6)])
    }

    @Test func clippingRowsAreCountedAndAdjustedOnlyOnRequest() {
        let rows = [row("/loud.flac", loudness: -23, truePeak: -2, status: .analysed),
                    row("/safe.flac", loudness: -23, truePeak: -9, status: .analysed),
                    row("/mp3.mp3", loudness: -23, truePeak: -2, status: .analysed)]
        let plan = assessment(rows)
        #expect(plan.clippingCount == 1)
        let adjusted = plan.jobFiles(preventClipping: true)
        #expect(adjusted[0].gain == 2)
        #expect(adjusted[1].gain == 5)
        #expect(adjusted[2].gain == 5)
        #expect(plan.jobFiles(preventClipping: false)[0].gain == 5)
    }

    @Test func theMP3WarningIsOnlyForOverwriting() {
        let rows = [row("/a.flac", loudness: -23, status: .analysed), row("/b.MP3", loudness: -23, status: .analysed)]
        #expect(assessment(rows, mode: .overwrite).needsMP3Warning)
        #expect(!assessment(rows, mode: .folder).needsMP3Warning)
        #expect(!assessment([rows[0]], mode: .overwrite).needsMP3Warning)
    }

    @Test func rowsWithoutALoudnessAreLeftOut() {
        let plan = assessment([row("/a.mp3", status: .analysed), row("/b.mp3", loudness: -20, status: .analysed)])
        #expect(plan.jobFiles(preventClipping: false).map(\.path) == ["/b.mp3"])
    }
}

struct NormalizeBasePathTests {
    @Test func aSingleFileUsesItsFolder() {
        #expect(NormalizeBasePath.common(of: ["/Music/A/one.flac"]) == "/Music/A")
    }

    @Test func filesInTheSameFolderShareIt() {
        #expect(NormalizeBasePath.common(of: ["/Music/A/one.flac", "/Music/A/two.flac"]) == "/Music/A")
    }

    @Test func theCommonPrefixIsOverEveryFileNotJustTheFirstAndLast() {
        let paths = ["/Music/A/x/1.flac", "/Music/B/2.flac", "/Music/A/y/3.flac"]
        #expect(NormalizeBasePath.common(of: paths) == "/Music")
        #expect(NormalizeBasePath.common(of: ["/Music/A/1.flac", "/Music/A/2.flac", "/Other/3.flac"]) == "/")
    }

    @Test func thePrefixStopsOnPathComponentBoundaries() {
        #expect(NormalizeBasePath.common(of: ["/Music/Album1/a.flac", "/Music/Album2/b.flac"]) == "/Music")
        #expect(NormalizeBasePath.common(of: ["/Music/Foo/a.flac", "/Music/FooBar/b.flac"]) == "/Music")
    }

    @Test func aFileDoesNotCountAsAFolderOfAnother() {
        #expect(NormalizeBasePath.common(of: ["/Music/a", "/Music/a/b.flac"]) == "/Music")
    }

    @Test func nothingGivesAnEmptyBase() {
        #expect(NormalizeBasePath.common(of: []) == "")
    }

    @Test func nestedFoldersKeepTheDeepestShared() {
        #expect(NormalizeBasePath.common(of: ["/m/a/b/c/1.flac", "/m/a/b/2.flac"]) == "/m/a/b")
    }
}

struct NormalizeProgressTests {
    @Test func countsFromZeroAndReachesTotalOnTheLastResult() {
        var progress = NormalizeProgress(kind: .analyse, total: 3)
        #expect(progress.label == "解析中 (0 / 3)")
        #expect(progress.fraction == 0)
        progress.record()
        #expect(progress.label == "解析中 (1 / 3)")
        progress.record(); progress.record()
        #expect(progress.label == "解析中 (3 / 3)") // stays visible until the job-finished event
        #expect(progress.fraction == 1)
    }

    @Test func extraResultsNeverPassTheTotal() {
        var progress = NormalizeProgress(kind: .apply, total: 1)
        progress.record(); progress.record()
        #expect(progress.completed == 1)
        #expect(progress.label == "適用中 (1 / 1)")
    }

    @Test func anEmptyTotalHasZeroFraction() {
        #expect(NormalizeProgress(kind: .apply, total: 0).fraction == 0)
    }
}

struct NormalizeWireTests {
    @Test func jobFilesAndOptionsEncodeAsGoReadsThem() throws {
        let files = [NormalizeJobFile(id: "u1", path: "/a.flac", gain: 2.5)]
        let options = NormalizeStartOptions(backup: true, mode: .folder, outputPath: "/out", basePath: "/m")
        let filesJSON = try JSONSerialization.jsonObject(with: JSONEncoder().encode(files)) as? [[String: Any]]
        #expect(filesJSON?.first?["id"] as? String == "u1")
        #expect(filesJSON?.first?["path"] as? String == "/a.flac")
        #expect(filesJSON?.first?["gain"] as? Double == 2.5)
        let optionsObject = try JSONSerialization.jsonObject(with: JSONEncoder().encode(options))
        let optionsJSON = try #require(optionsObject as? [String: Any])
        #expect(optionsJSON["backup"] as? Bool == false) // 別のフォルダ has no backup
        #expect(optionsJSON["basePath"] as? String == "/m")
        let output = try #require(optionsJSON["output"] as? [String: Any])
        #expect(output["mode"] as? String == "folder")
        #expect(output["path"] as? String == "/out")
    }

    @Test func backupIsOnlyEverSentForOverwriting() throws {
        let folder = NormalizeStartOptions(backup: true, mode: .folder, outputPath: "/out", basePath: "")
        #expect(folder.backup == false)
        let overwrite = NormalizeStartOptions(backup: true, mode: .overwrite, outputPath: "/ignored", basePath: "")
        #expect(overwrite.backup == true)
        #expect(overwrite.outputPath == "")
    }

    @Test func workerResultsDecode() throws {
        let analysis = try #require(NormalizeWorkerResult.parse(Data(#"""
        {"type":"analysis-result","id":"u1","path":"/a.flac","result":{"success":true,"loudness":-21.5,"truePeak":-1.25}}
        """#.utf8)))
        #expect(analysis.kind == .analysis)
        #expect(analysis.id == "u1")
        #expect(analysis.path == "/a.flac")
        #expect(analysis.outcome == NormalizeOutcome(success: true, loudness: -21.5, truePeak: -1.25, outputPath: nil, error: nil))

        let applied = try #require(NormalizeWorkerResult.parse(Data(#"""
        {"type":"normalize-result","id":"u2","path":"/b.mp3","result":{"success":false,"outputPath":"","error":"ffmpeg failed"}}
        """#.utf8)))
        #expect(applied.kind == .normalisation)
        #expect(applied.outcome.error == "ffmpeg failed")
        #expect(!applied.outcome.success)
    }

    @Test func aNumericIDIsKeptAsText() throws {
        let result = try #require(NormalizeWorkerResult.parse(Data(#"{"type":"analysis-result","id":12,"path":"/a","result":{"success":true,"loudness":-20,"truePeak":-3}}"#.utf8)))
        #expect(result.id == "12")
    }

    @Test func unknownOrBrokenResultsAreIgnored() {
        #expect(NormalizeWorkerResult.parse(Data(#"{"type":"other","id":"x","result":{"success":true}}"#.utf8)) == nil)
        #expect(NormalizeWorkerResult.parse(Data(#"{"type":"analysis-result","id":"x"}"#.utf8)) == nil)
        #expect(NormalizeWorkerResult.parse(Data("junk".utf8)) == nil)
    }

    @Test func jobFinishedFlags() throws {
        let done = try #require(NormalizeJobFinished.parse(Data(#"{"jobType":"analyze","scheduled":4}"#.utf8)))
        #expect(done.jobType == "analyze")
        #expect(done.scheduled == 4)
        #expect(!done.cancelled && !done.rejected)
        #expect(done.error == nil)
        let rejected = try #require(NormalizeJobFinished.parse(Data(#"{"jobType":"normalize","scheduled":0,"rejected":true,"error":"busy"}"#.utf8)))
        #expect(rejected.rejected)
        #expect(rejected.error == "busy")
        let cancelled = try #require(NormalizeJobFinished.parse(Data(#"{"jobType":"analyze","scheduled":4,"cancelled":true}"#.utf8)))
        #expect(cancelled.cancelled)
    }

    @Test func ffmpegStatusDecodes() throws {
        let available = try json(#"{"available":true,"path":"/opt/homebrew/bin/ffmpeg"}"#)
        let status = try #require(NormalizeFFmpegStatus.parse(available))
        #expect(status.available)
        #expect(status.path == "/opt/homebrew/bin/ffmpeg")
        let unavailable = try json(#"{"available":false}"#)
        #expect(NormalizeFFmpegStatus.parse(unavailable)?.available == false)
        #expect(NormalizeFFmpegStatus.parse(.null) == nil)
    }
}

struct NormalizeWordingTests {
    @Test func confirmationsAreTheWebsWords() {
        #expect(NormalizeWording.clippingMessage(count: 3).contains("3個のWAV/FLACファイル"))
        #expect(NormalizeWording.clippingMessage(count: 3).contains("音割れ"))
        #expect(NormalizeWording.mp3Message.contains("再エンコード"))
    }

    @Test func ffmpegBannerNamesTheFix() {
        #expect(NormalizeWording.ffmpegMissing.contains("brew install ffmpeg"))
    }
}

// MARK: - The contract mapping (`previewNormalisation` / `normaliseAudio` / jobs / grants)

struct NormalizeContractTests {
    @Test func theBodyCarriesTracksAndGrantsTogetherWithTheTargetAndNoProfile() throws {
        let request = NormalizeRequest(trackIDs: ["t-1"], grantIDs: ["g-a"], preventClipping: true, targetLUFS: -18,
                                       mode: .overwrite, backup: true, outputGrantID: nil)
        let body = ContractNormalizeBackend.body(for: request)
        #expect(body.trackIds == ["t-1"])
        #expect(body.grantIds == ["g-a"])
        #expect(body.preventClipping == true)
        #expect(body.targetMetric == .integratedLufs)
        #expect(body.targetValue == -18)
        #expect(body.outputMode == .overwrite)
        #expect(body.backup == true)
        #expect(body.outputGrantId == nil)
        #expect(body.preserveRelativeHierarchy == true)
        #expect(body.profile == nil)
    }

    @Test func aSeparateBodyNamesTheOutputFolderGrantAndOmitsEmptyLists() throws {
        let request = NormalizeRequest(trackIDs: [], grantIDs: ["g-a"], preventClipping: false, targetLUFS: -14,
                                       mode: .folder, backup: true, outputGrantID: "out-1")
        let body = ContractNormalizeBackend.body(for: request)
        #expect(body.trackIds == nil)
        #expect(body.grantIds == ["g-a"])
        #expect(body.outputMode == .separate)
        #expect(body.outputGrantId == "out-1")
        #expect(body.backup == false)
    }

    @Test func aJobEventNamesItsJobAndEitherTheChangedItemOrTheEnd() throws {
        let changed = try #require(NormalizeJobEvent.parse(Data(#"{"topic":"jobs","kind":"jobs.itemChanged","payload":{"kind":"jobs.itemChanged","jobId":"j1","itemId":"i1","resultKind":"normalisationItemResult"}}"#.utf8)))
        #expect(changed == .itemChanged(jobID: "j1"))
        let finished = try #require(NormalizeJobEvent.parse(Data(#"{"topic":"jobs","kind":"jobs.completed","payload":{"kind":"jobs.completed","jobId":"j1","jobRevision":"3","status":"partiallySucceeded","resultKind":"normalisationResult"}}"#.utf8)))
        #expect(finished == .completed(jobID: "j1", status: "partiallySucceeded"))
        #expect(NormalizeJobEvent.parse(Data(#"{"topic":"library","kind":"library.changed","payload":{"kind":"library.changed"}}"#.utf8)) == nil)
    }

    @Test func droppedPathsPostToGrantDroppedFilesAndGetTheGrantsBack() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            let result = #"{"grants":[{"grantId":"g-1","displayName":"a.flac","kind":"file","expiresAt":"2026-11-08T12:00:00Z"}],"status":"selected"}"#
            transport.deliver(completion: ContractCompletion(handle: handle, status: 0,
                                                             json: successCompletion(id, operation: "grantDroppedFiles", result: result)))
        }
        let grants = try await ContractNormalizeBackend(transport: transport).grantDroppedFiles(paths: ["/m/a.flac"])
        #expect(grants == [NormalizeGrant(id: "g-1", name: "a.flac", isFolder: false)])
        let sent = try #require(invoker.sent.first?.request)
        #expect(sent["operationId"] as? String == "grantDroppedFiles")
        let body = (sent["input"] as? [String: Any])?["body"] as? [String: Any]
        #expect(body?["paths"] as? [String] == ["/m/a.flac"])
    }

    @Test func cancelReadsTheJobsRevisionAndPostsCancelJobWithIt() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            let operation = request["operationId"] as? String ?? ""
            let job = #"{"jobId":"j1","operationId":"normaliseAudio","ownerDeviceId":"dev","status":"running","revision":"2","progress":{"stage":"running","itemsDone":0},"resumeCapability":"none"}"#
            transport.deliver(completion: ContractCompletion(handle: handle, status: 0,
                                                             json: successCompletion(id, operation: operation, result: job)))
        }
        try await ContractNormalizeBackend(transport: transport).cancelJob("j1")
        let sent = invoker.sent.map { $0.request }
        #expect(sent.map { $0["operationId"] as? String } == ["getJob", "cancelJob"])
        #expect((sent[1]["input"] as? [String: Any])?["path"] as? [String: String] == ["id": "j1"])
        let body = (sent[1]["input"] as? [String: Any])?["body"] as? [String: Any]
        #expect(body?["expectedRevision"] as? String == "2")
    }

    @Test func theNormalisationOperationsAreInTheRouteTable() {
        for operation in ["selectLocalFiles", "grantDroppedFiles", "previewNormalisation", "normaliseAudio", "getJob",
                          "listJobItems", "cancelJob", "getDependencies", "subscribeEvents"] {
            #expect(ContractRoutes.route(for: operation) != nil, "\(operation) has no route")
        }
    }
}
