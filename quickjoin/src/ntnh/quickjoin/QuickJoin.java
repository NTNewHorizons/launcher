package ntnh.quickjoin;

import cpw.mods.fml.client.FMLClientHandler;
import cpw.mods.fml.common.FMLCommonHandler;
import cpw.mods.fml.common.Mod;
import cpw.mods.fml.common.event.FMLConstructionEvent;
import cpw.mods.fml.common.event.FMLPostInitializationEvent;
import cpw.mods.fml.common.eventhandler.SubscribeEvent;
import cpw.mods.fml.common.gameevent.TickEvent;
import cpw.mods.fml.relauncher.Side;
import java.io.File;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.List;
import net.minecraft.client.Minecraft;
import net.minecraft.client.gui.GuiMainMenu;
import net.minecraft.client.gui.GuiScreen;
import net.minecraft.client.multiplayer.ServerData;

/** Opens the world or server that was clicked in the NTNH Launcher, once the main menu is up. */
@Mod(modid = "ntnhquickjoin", name = "NTNH Quick Join", version = "1.5", acceptableRemoteVersions = "*")
public class QuickJoin {
    private File file;
    private int menuTicks;
    private boolean done;

    @Mod.EventHandler
    public void construct(FMLConstructionEvent e) {
        if (FMLCommonHandler.instance().getSide() == Side.CLIENT) Icon.set(Minecraft.func_71410_x().field_71412_D);
    }

    @Mod.EventHandler
    public void post(FMLPostInitializationEvent e) {
        if (FMLCommonHandler.instance().getSide() != Side.CLIENT) return;
        file = new File(Minecraft.func_71410_x().field_71412_D, "ntnh-quickjoin.txt");
        FMLCommonHandler.instance().bus().register(this);
    }

    private static boolean isMenu(GuiScreen s) {
        return s instanceof GuiMainMenu || s != null && s.getClass().getName().startsWith("lumien.custommainmenu.");
    }

    @SubscribeEvent
    public void tick(TickEvent.ClientTickEvent e) {
        if (done || e.phase != TickEvent.Phase.END) return;
        Minecraft mc = Minecraft.func_71410_x();
        if (mc.field_71441_e != null) { stop(); return; }
        if (!isMenu(mc.field_71462_r)) { menuTicks = 0; return; }
        if (++menuTicks < 10) return;
        Recipes.write(mc.field_71412_D);
        Names.write(mc.field_71412_D, mc.func_135016_M().func_135041_c().func_135034_a());
        Pictures.start(mc.field_71412_D);
        if (!file.isFile()) { stop(); return; }
        try {
            List<String> l = Files.readAllLines(file.toPath(), StandardCharsets.UTF_8);
            stop();
            if (l.size() < 4 || Math.abs(System.currentTimeMillis() - Long.parseLong(l.get(3).trim())) > 45 * 60 * 1000L) return;
            String kind = l.get(0), id = l.get(1), name = l.get(2);
            if (kind.equals("world") && new File(new File(mc.field_71412_D, "saves"), id + "/level.dat").isFile()) {
                FMLClientHandler.instance().tryLoadExistingWorld(null, id, name);
            } else if (kind.equals("server")) {
                // Forge fills this list when the Multiplayer screen opens, and needs it to connect.
                FMLClientHandler.instance().setupServerList();
                FMLClientHandler.instance().connectToServer(mc.field_71462_r, new ServerData(name, id));
            }
        } catch (Exception x) {
            stop();
            x.printStackTrace();
        }
    }

    private void stop() {
        done = true;
        file.delete();
        FMLCommonHandler.instance().bus().unregister(this);
    }
}
