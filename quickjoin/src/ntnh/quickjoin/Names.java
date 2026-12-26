package ntnh.quickjoin;

import cpw.mods.fml.common.Loader;
import cpw.mods.fml.common.ModContainer;
import java.io.BufferedReader;
import java.io.File;
import java.lang.reflect.Method;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.StandardCopyOption;
import java.util.ArrayList;
import java.util.Collection;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import net.minecraft.client.Minecraft;
import net.minecraft.item.Item;
import net.minecraft.item.ItemStack;
import net.minecraft.util.StatCollector;
import net.minecraftforge.oredict.OreDictionary;

/** Writes down what every item is called, so the launcher can show recipes in words. */
class Names {
    private static final Pattern USED = Pattern.compile("\"([^\":\\s]+:[^\"\\s]+)\"\\s*,\\s*\\d+\\s*,\\s*(\\d+)");

    private static final Pattern NAMED = Pattern.compile("\"name\"\\s*:\\s*\"([^\"]+)\"");

    static void write(File dir, String lang) {
        try {
            File out = new File(dir, "ntnh-names.txt");
            int h = 1;
            for (ModContainer m : Loader.instance().getActiveModList()) h = h * 31 + (m.getModId() + m.getVersion()).hashCode();
            String sign = "v\t1\t" + lang + "\t" + Integer.toHexString(h);
            if (out.isFile()) try (BufferedReader r = Files.newBufferedReader(out.toPath(), StandardCharsets.UTF_8)) {
                if (sign.equals(r.readLine())) return;
            }
            File tmp = new File(dir, "ntnh-names.tmp");
            Files.write(tmp.toPath(), collect(sign, new File(dir, "config/hbmRecipes")), StandardCharsets.UTF_8);
            Files.move(tmp.toPath(), out.toPath(), StandardCopyOption.REPLACE_EXISTING);
        } catch (Throwable t) {
            System.out.println("[NTNH Quick Join] item names were not written: " + t);
        }
    }

    static List<String> collect(String sign, File recipes) {
        List<String> l = new ArrayList<>();
        l.add(sign);
        Map<String, Set<Integer>> used = new HashMap<>();
        File[] files = recipes.listFiles();
        if (files != null) for (File f : files) {
            if (!f.getName().endsWith(".json")) continue;
            try {
                String text = new String(Files.readAllBytes(f.toPath()), StandardCharsets.UTF_8).replace("\\/", "/");
                Matcher m = NAMED.matcher(text);
                while (m.find()) if (StatCollector.func_94522_b(m.group(1))) l.add("r\t" + m.group(1) + "\t" + clean(StatCollector.func_74838_a(m.group(1))));
                m = USED.matcher(text);
                while (m.find()) used.computeIfAbsent(m.group(1), k -> new HashSet<>()).add(Integer.parseInt(m.group(2)));
            } catch (Exception x) { /* that file is skipped */ }
        }
        for (Object k : new ArrayList<Object>(Item.field_150901_e.func_148742_b())) {
            Object o = Item.field_150901_e.func_82594_a(k);
            if (!(o instanceof Item)) continue;
            Item it = (Item) o;
            Set<Integer> done = new HashSet<>();
            List<Object> subs = new ArrayList<>();
            try { it.func_150895_a(it, it.func_77640_w(), subs); } catch (Throwable t) { /* the plain item below still counts */ }
            for (Object s : subs) if (s instanceof ItemStack && ((ItemStack) s).func_77973_b() == it && done.size() < 2000) add(l, k, (ItemStack) s, done, true);
            if (used.containsKey(k.toString())) for (int meta : used.get(k.toString())) add(l, k, new ItemStack(it, 1, meta), done, false);
            if (!done.contains(0)) add(l, k, new ItemStack(it, 1, 0), done, false);
        }
        for (String n : OreDictionary.getOreNames()) try {
            List<ItemStack> of = OreDictionary.getOres(n);
            if (of.isEmpty()) continue;
            ItemStack s = of.get(0);
            if (s.func_77960_j() == OreDictionary.WILDCARD_VALUE) s = new ItemStack(s.func_77973_b(), 1, 0);
            l.add("o\t" + n + "\t" + of.size() + "\t" + clean(s.func_82833_r()));
        } catch (Throwable t) { /* one broken name */ }
        try {
            Object all = Class.forName("com.hbm.inventory.fluid.Fluids").getMethod("getAll").invoke(null);
            for (int i = 0; i < java.lang.reflect.Array.getLength(all); i++) named(l, "f", java.lang.reflect.Array.get(all, i), null);
        } catch (Throwable t) { /* no HBM, or a different one */ }
        try {
            Object all = Class.forName("com.hbm.inventory.material.Mats").getField("orderedList").get(null);
            for (Object m : (Collection<?>) all) named(l, "m", m, ((String[]) m.getClass().getField("names").get(m))[0]);
        } catch (Throwable t) { /* same */ }
        return l;
    }

    private static void named(List<String> l, String kind, Object o, String key) throws Exception {
        Method loc = o.getClass().getMethod("getLocalizedName");
        if (key == null) key = (String) o.getClass().getMethod("getName").invoke(o);
        l.add(kind + "\t" + key + "\t" + clean((String) loc.invoke(o)));
    }

    private static void add(List<String> l, Object id, ItemStack s, Set<Integer> done, boolean listed) {
        int meta = s.func_77960_j();
        if (!done.add(meta)) return;
        try {
            String n = clean(s.func_82833_r());
            if (!n.isEmpty()) l.add((listed ? "i\t" : "h\t") + id + "\t" + meta + "\t" + n);
        } catch (Throwable t) { /* an item that cannot name itself */ }
    }

    private static String clean(String s) {
        return s == null ? "" : s.replaceAll("\u00a7.", "").replaceAll("[\\t\\r\\n]+", " ").trim();
    }
}
