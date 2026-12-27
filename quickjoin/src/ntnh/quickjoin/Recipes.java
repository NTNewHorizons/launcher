package ntnh.quickjoin;

import cpw.mods.fml.common.Loader;
import cpw.mods.fml.common.ModContainer;
import java.io.File;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.StandardCopyOption;
import java.util.ArrayList;
import java.util.Collection;
import java.util.List;
import java.util.Map;

/**
 * HBM writes its own recipe lists (_hbmCrucible.json and so on) only for machines without a list of the player's. After an
 * update the launcher needs HBM's new list next to the player's, to put the two together. This has HBM write the missing
 * ones, then load everything again the way it does when a server is left.
 */
class Recipes {
    static void write(File game) {
        int h = 1;
        for (ModContainer m : Loader.instance().getActiveModList()) h = h * 31 + (m.getModId() + m.getVersion()).hashCode();
        refresh(game, Integer.toHexString(h));
    }

    static boolean refresh(File game, String mods) {
        try {
            Class<?> c;
            try { c = Class.forName("com.hbm.inventory.recipes.loader.SerializableRecipe"); } catch (ClassNotFoundException x) { return false; }
            if (!((Map<?, ?>) c.getField("recipeSyncHandlers").get(null)).isEmpty()) return false; // a server's recipes are in use
            File dir = new File(game, "config/hbmRecipes"), mark = new File(game, "ntnh-recipes.txt");
            List<Object> own = new ArrayList<>();
            List<String> sign = new ArrayList<>();
            sign.add(mods);
            for (Object r : (Collection<?>) c.getField("recipeHandlers").get(null)) {
                String n = (String) c.getMethod("getFileName").invoke(r);
                if (!new File(dir, n).isFile() || !new File(dir, "_" + n).isFile()) continue;
                own.add(r);
                sign.add(n);
            }
            if (own.isEmpty() || mark.isFile() && sign.equals(Files.readAllLines(mark.toPath(), StandardCharsets.UTF_8))) return false;
            Collection<?> listeners = (Collection<?>) c.getField("additionalListeners").get(null);
            try {
                for (Object r : own) {
                    String n = (String) c.getMethod("getFileName").invoke(r);
                    try {
                        c.getMethod("deleteRecipes").invoke(r);
                        c.getMethod("registerDefaults").invoke(r);
                        if (!listeners.isEmpty()) {
                            java.lang.reflect.Method load = Class.forName("api.hbm.recipe.IRecipeRegisterListener").getMethod("onRecipeLoad", String.class);
                            for (Object l : listeners) load.invoke(l, r.getClass().getSimpleName());
                        }
                        File tmp = new File(dir, "_" + n + ".ntnh-new");
                        c.getMethod("writeTemplateFile", File.class).invoke(r, tmp);
                        Files.move(tmp.toPath(), new File(dir, "_" + n).toPath(), StandardCopyOption.REPLACE_EXISTING);
                    } catch (Throwable t) {
                        System.out.println("[NTNH Quick Join] HBM's list " + n + " was not written: " + t + " " + t.getCause());
                    }
                }
            } finally {
                c.getMethod("initialize").invoke(null); // the player's lists count again
            }
            Files.write(mark.toPath(), sign, StandardCharsets.UTF_8);
            System.out.println("[NTNH Quick Join] wrote HBM's own version of " + own.size() + " recipe lists");
            return true;
        } catch (Throwable t) {
            System.out.println("[NTNH Quick Join] HBM's recipe lists were not checked: " + t);
            return false;
        }
    }
}
