import { useCallback, useEffect, useRef, useState } from "react";

// Native Web Speech — zero deps. Degrades silently where unsupported (text still works).
type SR = typeof window & { webkitSpeechRecognition?: any; SpeechRecognition?: any };

export function useVoice(onTranscript: (text: string) => void) {
  const [listening, setListening] = useState(false);
  const [speakOn, setSpeakOn] = useState(true);
  const recRef = useRef<any>(null);
  const cb = useRef(onTranscript);
  cb.current = onTranscript;

  const supported = typeof window !== "undefined" &&
    !!((window as SR).SpeechRecognition || (window as SR).webkitSpeechRecognition);

  useEffect(() => {
    if (!supported) return;
    const Ctor = (window as SR).SpeechRecognition || (window as SR).webkitSpeechRecognition;
    const r = new Ctor();
    r.lang = navigator.language || "en-US";
    r.interimResults = false;
    r.maxAlternatives = 1;
    r.onresult = (e: any) => cb.current(e.results[0][0].transcript);
    r.onend = () => setListening(false);
    r.onerror = () => setListening(false);
    recRef.current = r;
    return () => { try { r.abort(); } catch { /* noop */ } };
  }, [supported]);

  const listen = useCallback(() => {
    if (!recRef.current || listening) return;
    try { recRef.current.start(); setListening(true); } catch { /* already running */ }
  }, [listening]);

  const speak = useCallback((text: string) => {
    if (!speakOn || !("speechSynthesis" in window) || !text) return;
    window.speechSynthesis.cancel();
    const u = new SpeechSynthesisUtterance(text);
    u.lang = navigator.language || "en-US";
    u.rate = 1.05;
    window.speechSynthesis.speak(u);
  }, [speakOn]);

  return { supported, listening, listen, speak, speakOn, setSpeakOn };
}
