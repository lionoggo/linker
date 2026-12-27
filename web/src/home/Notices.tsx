import { ElevateBanner, HelperRecoveryNotice, HelperStaleBanner } from "../components/Enhanced";

// Notices are what needs a look now, above the home page's cards: they are
// not cards, so nobody can arrange them away. Traffic that goes around
// Linker is the status card's to say (health.ts).
export function Notices() {
  return (
    <>
      <HelperStaleBanner />
      <HelperRecoveryNotice />
      <ElevateBanner />
    </>
  );
}
