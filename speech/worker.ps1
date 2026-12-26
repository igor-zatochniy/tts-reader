$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Speech
Add-Type -ReferencedAssemblies ([System.Speech.Synthesis.SpeechSynthesizer].Assembly.Location) -TypeDefinition @'
using System;
using System.Text;
using System.Speech.Synthesis;

public static class FolioVoice {
    static string Decode(string data) {
        return Encoding.UTF8.GetString(Convert.FromBase64String(data));
    }

    public static void Run() {
        using (var voice = new SpeechSynthesizer()) {
            string current = null;
            bool paused = false;
            string pending = null;
            int previous = 0, bytes = 0;
            voice.SpeakProgress += (s, e) => {
                int at = e.CharacterPosition;
                if (at < previous || at >= current.Length) return;
                bytes += Encoding.UTF8.GetByteCount(current.Substring(previous, at - previous));
                previous = at;
                Console.WriteLine("word " + bytes);
            };
            voice.SpeakCompleted += (s, e) => {
                Console.WriteLine(e.Error == null && !e.Cancelled ? "done" : "failed");
            };
            string line;
            while ((line = Console.ReadLine()) != null) {
                if (line.StartsWith("say ")) {
                    current = Decode(line.Substring(4));
                    previous = bytes = 0;
                    if (paused) pending = current;
                    else voice.SpeakAsync(current);
                    continue;
                }
                if (line == "pause") {
                    paused = true;
                    voice.Pause();
                } else if (line == "resume") {
                    paused = false;
                    voice.Resume();
                    if (pending != null) {
                        voice.SpeakAsync(pending);
                        pending = null;
                    }
                } else if (line.StartsWith("volume ")) {
                    voice.Volume = Int32.Parse(line.Substring(7));
                } else if (line.StartsWith("init ")) {
                    string[] values = line.Split(' ');
                    voice.Rate = Int32.Parse(values[1]);
                    voice.Volume = Int32.Parse(values[2]);
                    if (values[3].Length > 0) voice.SelectVoice(Decode(values[3]));
                } else {
                    throw new InvalidOperationException();
                }
                Console.WriteLine("ok");
            }
        }
    }
}
'@
[FolioVoice]::Run()
