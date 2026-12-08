import { shallowRef } from "vue";
import type { LoadProfile } from "../types";

// A template draft handed from the template picker to the profile form.
export const profileDraft = shallowRef<LoadProfile | null>(null);
