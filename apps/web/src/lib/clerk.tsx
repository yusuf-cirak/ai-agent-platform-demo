import type { ReactNode } from "react";
import {
  ClerkProvider,
  SignedIn,
  SignedOut,
  RedirectToSignIn,
} from "@clerk/clerk-react";

const PK = import.meta.env.VITE_CLERK_PUBLISHABLE_KEY as string | undefined;

/** True when Clerk keys are configured. When false the app runs in dev-bypass (AUTH_DISABLED). */
export const clerkEnabled = !!PK;

/** Wraps children in ClerkProvider when keys are set; otherwise renders them directly (dev). */
export function AuthProvider({ children }: { children: ReactNode }) {
  if (!clerkEnabled) return <>{children}</>;
  return (
    <ClerkProvider publishableKey={PK!} afterSignOutUrl="/">
      {children}
    </ClerkProvider>
  );
}

/** Gate that requires sign-in when Clerk is enabled; passthrough in dev-bypass. */
export function Protected({ children }: { children: ReactNode }) {
  if (!clerkEnabled) return <>{children}</>;
  return (
    <>
      <SignedIn>{children}</SignedIn>
      <SignedOut>
        <RedirectToSignIn />
      </SignedOut>
    </>
  );
}
