import type { ReactNode } from "react";
import {
  ClerkProvider,
  SignedIn,
  SignedOut,
  RedirectToSignIn,
} from "@clerk/clerk-react";

const PK = import.meta.env.VITE_CLERK_PUBLISHABLE_KEY as string | undefined;

/**
 * True when Clerk keys are configured AND dev-bypass isn't forced. False → the app runs in
 * dev-bypass (matches the api's AUTH_DISABLED). `VITE_DEV_BYPASS=1` (set by the Tilt dev env)
 * forces bypass even when a publishable key is present, so `tilt up` gives a login-free stack.
 */
export const clerkEnabled = !!PK && import.meta.env.VITE_DEV_BYPASS !== "1";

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
