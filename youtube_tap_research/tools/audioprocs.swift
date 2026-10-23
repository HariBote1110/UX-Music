// Core Audio のプロセスオブジェクトを一覧し、出力中のプロセスを表示する（読み取り専用）。
// 使い方: audioprocs [--all]   既定は IsRunningOutput/Input が true のものだけ。
import CoreAudio
import Foundation
import Darwin

@_silgen_name("responsibility_get_pid_responsible_for_pid") func responsiblePID(_ pid: pid_t) -> pid_t

func get<T>(_ obj: AudioObjectID, _ sel: AudioObjectPropertySelector, _ initial: T) -> T? {
    var addr = AudioObjectPropertyAddress(mSelector: sel, mScope: kAudioObjectPropertyScopeGlobal, mElement: kAudioObjectPropertyElementMain)
    var v = initial; var size = UInt32(MemoryLayout<T>.size)
    return AudioObjectGetPropertyData(obj, &addr, 0, nil, &size, &v) == noErr ? v : nil
}
func path(_ pid: pid_t) -> String {
    var buf = [CChar](repeating: 0, count: 4096)
    return proc_pidpath(pid, &buf, 4096) > 0 ? String(cString: buf) : "?"
}
func ppid(_ pid: pid_t) -> pid_t {
    var info = proc_bsdinfo()
    return proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &info, Int32(MemoryLayout<proc_bsdinfo>.size)) > 0 ? pid_t(info.pbi_ppid) : -1
}
var addr = AudioObjectPropertyAddress(mSelector: kAudioHardwarePropertyProcessObjectList, mScope: kAudioObjectPropertyScopeGlobal, mElement: kAudioObjectPropertyElementMain)
var size: UInt32 = 0
AudioObjectGetPropertyDataSize(AudioObjectID(kAudioObjectSystemObject), &addr, 0, nil, &size)
var list = [AudioObjectID](repeating: 0, count: Int(size) / 4)
AudioObjectGetPropertyData(AudioObjectID(kAudioObjectSystemObject), &addr, 0, nil, &size, &list)
let all = CommandLine.arguments.contains("--all")
for o in list {
    let pid: Int32 = get(o, kAudioProcessPropertyPID, Int32(0)) ?? -1
    let out: UInt32 = get(o, kAudioProcessPropertyIsRunningOutput, UInt32(0)) ?? 0
    let inp: UInt32 = get(o, kAudioProcessPropertyIsRunningInput, UInt32(0)) ?? 0
    let run: UInt32 = get(o, kAudioProcessPropertyIsRunning, UInt32(0)) ?? 0
    var bundle = ""
    if let b: CFString = get(o, kAudioProcessPropertyBundleID, "" as CFString) { bundle = b as String }
    if !all && out == 0 && inp == 0 && run == 0 { continue }
    print("obj=\(o) pid=\(pid) ppid=\(ppid(pid)) resp=\(responsiblePID(pid)) run=\(run) out=\(out) in=\(inp) bundle=\(bundle) path=\((path(pid) as NSString).lastPathComponent)")
}
