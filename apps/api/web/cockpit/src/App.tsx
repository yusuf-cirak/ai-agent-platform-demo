import { Navigate, Route, Routes } from "react-router-dom";
import { useAuth } from "./lib/auth";
import { Login } from "./screens/Login";
import { Home } from "./screens/Home";
import { Fleet } from "./screens/Fleet";
import { Placeholder } from "./screens/Placeholder";

export function App() {
  const { me, loading } = useAuth();

  if (loading) {
    return (
      <div className="min-h-dvh grid place-items-center">
        <div className="font-mono text-sm text-faint animate-pulse">booting cockpit…</div>
      </div>
    );
  }

  if (!me) {
    return (
      <Routes>
        <Route path="/login" element={<Login />} />
        <Route path="*" element={<Navigate to="/login" replace />} />
      </Routes>
    );
  }

  return (
    <Routes>
      <Route path="/" element={<Home />} />
      <Route path="/fleet" element={<Fleet />} />
      <Route path="/agents" element={<Placeholder title="Agents" note="agent builder — next slice" />} />
      <Route path="/connectors" element={<Placeholder title="Connectors" note="connector catalog + health — next slice" />} />
      <Route path="/loops" element={<Placeholder title="Loops" note="multi-agent work graph — next slice" />} />
      <Route path="/login" element={<Navigate to="/" replace />} />
      <Route path="*" element={<Navigate to="/" replace />} />
    </Routes>
  );
}
