<script>
  import UserRound from '@lucide/svelte/icons/user-round';
  import Folder from '@lucide/svelte/icons/folder';
  import Wrench from '@lucide/svelte/icons/wrench';
  import Building from '@lucide/svelte/icons/building-2';
  import MapPin from '@lucide/svelte/icons/map-pin';
  import Heart from '@lucide/svelte/icons/heart';
  import Lightbulb from '@lucide/svelte/icons/lightbulb';
  import MoonStar from '@lucide/svelte/icons/moon-star';
  let { type, size = 16, ...attrs } = $props();
  const icons = { person: UserRound, project: Folder, tool: Wrench, organization: Building,
    place: MapPin, preference: Heart, concept: Lightbulb, phrase: MoonStar };
  const Icon = $derived(icons[type] || Lightbulb);
</script>

<Icon {size} strokeWidth={1.8} {...attrs} />
