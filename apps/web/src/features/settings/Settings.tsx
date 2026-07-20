import { useEffect, useState } from "react";
import { useTheme } from "next-themes";
import { UserProfile } from "@clerk/clerk-react";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Badge } from "@/components/ui/badge";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { clerkEnabled } from "@/lib/clerk";
import { useMe } from "@/features/workspaces/queries";

export function Settings() {
  return (
    <div className="space-y-6">
      <header>
        <h1 className="text-2xl font-semibold tracking-tight">Settings</h1>
        <p className="mt-1 text-sm text-muted-foreground">
          Your profile, appearance, and preferences.
        </p>
      </header>

      <Tabs defaultValue="profile" className="space-y-4">
        <TabsList>
          <TabsTrigger value="profile">Profile</TabsTrigger>
          <TabsTrigger value="appearance">Appearance</TabsTrigger>
          <TabsTrigger value="language">Language</TabsTrigger>
          <TabsTrigger value="notifications">Notifications</TabsTrigger>
        </TabsList>

        <TabsContent value="profile">
          <ProfileSection />
        </TabsContent>
        <TabsContent value="appearance">
          <AppearanceSection />
        </TabsContent>
        <TabsContent value="language">
          <LanguageSection />
        </TabsContent>
        <TabsContent value="notifications">
          <NotificationsSection />
        </TabsContent>
      </Tabs>
    </div>
  );
}

function ProfileSection() {
  // With Clerk, hand the whole account surface (name/email/password/MFA) to its
  // hosted component. In dev-bypass there's no identity provider — show read-only info.
  if (clerkEnabled) {
    return (
      <Card>
        <CardHeader>
          <CardTitle>Profile</CardTitle>
          <CardDescription>
            Manage your name, email, password, and security.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <UserProfile routing="hash" />
        </CardContent>
      </Card>
    );
  }
  return <DevProfile />;
}

function DevProfile() {
  const me = useMe();
  return (
    <Card>
      <CardHeader>
        <CardTitle>Profile</CardTitle>
        <CardDescription>
          Sign-in is disabled in dev (AUTH_DISABLED). Account management appears
          here once Clerk keys are configured.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {me.isLoading ? (
          <Skeleton className="h-16 rounded-lg" />
        ) : (
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Name" value={me.data?.user.name || "—"} />
            <Field label="Email" value={me.data?.user.email || "—"} />
            <Field label="User ID" value={me.data?.user.id || "—"} mono />
            <Field
              label="Active workspace"
              value={me.data?.active_workspace || "—"}
              mono
            />
          </div>
        )}
      </CardContent>
    </Card>
  );
}

function Field({ label, value, mono }: { label: string; value: string; mono?: boolean }) {
  return (
    <div className="space-y-1">
      <Label className="text-muted-foreground">{label}</Label>
      <p className={mono ? "font-mono text-sm break-all" : "text-sm"}>{value}</p>
    </div>
  );
}

function AppearanceSection() {
  const { theme, setTheme } = useTheme();
  const [density, setDensity] = useState("comfortable");
  // Avoid a value/DOM mismatch: next-themes resolves theme only after mount.
  const [mounted, setMounted] = useState(false);

  useEffect(() => {
    setMounted(true);
    setDensity(localStorage.getItem("aap_density") || "comfortable");
  }, []);

  const changeDensity = (v: string) => {
    setDensity(v);
    localStorage.setItem("aap_density", v);
    document.documentElement.classList.toggle("aap-compact", v === "compact");
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle>Appearance</CardTitle>
        <CardDescription>Theme and layout density. Dark is the default.</CardDescription>
      </CardHeader>
      <CardContent className="space-y-5">
        <div className="grid gap-2 sm:max-w-xs">
          <Label>Theme</Label>
          <Select value={mounted ? theme ?? "system" : "dark"} onValueChange={setTheme}>
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="dark">Dark</SelectItem>
              <SelectItem value="light">Light</SelectItem>
              <SelectItem value="system">System</SelectItem>
            </SelectContent>
          </Select>
        </div>

        <div className="grid gap-2 sm:max-w-xs">
          <Label className="flex items-center gap-2">
            Density
            <Badge variant="secondary" className="font-normal">experimental</Badge>
          </Label>
          <Select value={density} onValueChange={changeDensity}>
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="comfortable">Comfortable</SelectItem>
              <SelectItem value="compact">Compact</SelectItem>
            </SelectContent>
          </Select>
        </div>
      </CardContent>
    </Card>
  );
}

function LanguageSection() {
  const [lang, setLang] = useState("en");
  useEffect(() => setLang(localStorage.getItem("aap_lang") || "en"), []);

  const change = (v: string) => {
    setLang(v);
    localStorage.setItem("aap_lang", v);
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          Language
          <Badge variant="secondary" className="font-normal">coming soon</Badge>
        </CardTitle>
        <CardDescription>
          Preferred language. Full translations land later — this saves your choice.
        </CardDescription>
      </CardHeader>
      <CardContent>
        <div className="grid gap-2 sm:max-w-xs">
          <Label>Language</Label>
          <Select value={lang} onValueChange={change}>
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="en">English</SelectItem>
              <SelectItem value="tr">Türkçe</SelectItem>
            </SelectContent>
          </Select>
        </div>
      </CardContent>
    </Card>
  );
}

function NotificationsSection() {
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          Notifications
          <Badge variant="secondary" className="font-normal">coming soon</Badge>
        </CardTitle>
        <CardDescription>
          Email and in-app notification preferences will be configurable here.
        </CardDescription>
      </CardHeader>
    </Card>
  );
}
