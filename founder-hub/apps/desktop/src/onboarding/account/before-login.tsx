import { t } from "@lingui/core/macro";
import { Trans } from "@lingui/react/macro";
import { useRef, useState } from "react";

import { CircleNotch } from "@anlg/ui/components/icons";
import { toast } from "@anlg/ui/components/ui/toast";

import { OnboardingButton } from "../shared";

import { useAuth } from "~/auth";

export function BeforeLogin() {
  const auth = useAuth();
  const [isOpening, setIsOpening] = useState(false);
  const openingRef = useRef(false);

  const handleSignIn = () => {
    if (openingRef.current) return;
    openingRef.current = true;
    setIsOpening(true);
    void auth
      .signIn()
      .catch(() => {
        toast.error(t`Couldn't open sign-in. Try again.`);
      })
      .finally(() => {
        openingRef.current = false;
        setIsOpening(false);
      });
  };

  return (
    <div className="flex flex-col items-start gap-4">
      <OnboardingButton
        onClick={handleSignIn}
        disabled={isOpening}
        className="flex items-center gap-2 px-6 py-2 text-sm disabled:opacity-70"
      >
        {isOpening ? (
          <CircleNotch
            className="size-3.5 animate-spin motion-reduce:animate-none"
            aria-hidden="true"
          />
        ) : null}
        <Trans>Get started</Trans>
      </OnboardingButton>
    </div>
  );
}
